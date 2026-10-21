package iam

import (
	"context"
	"errors"
	"fmt"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/iam"
	"poncis/backend/internal/data/postgres"
	"poncis/backend/internal/data/postgres/ent/commentdetail"
	"poncis/backend/internal/data/postgres/ent/membership"
	"poncis/backend/internal/data/postgres/ent/page"
	"poncis/backend/internal/data/postgres/ent/projectdetail"
	"poncis/backend/internal/data/postgres/ent/projectset"
	"poncis/backend/internal/data/postgres/ent/role"
	"poncis/backend/internal/data/postgres/ent/roledetail"
	"poncis/backend/internal/data/postgres/ent/sourcedetail"
	"poncis/backend/internal/data/postgres/ent/team"
	"poncis/backend/internal/data/postgres/ent/term"
	"poncis/backend/internal/data/postgres/ent/termbase"
	"poncis/backend/internal/data/postgres/ent/translation"
)

type AccessRepository struct{ db postgres.DBTX }

type ownershipStep struct{ table, parent string }
type ownershipPath struct {
	scope string
	steps []ownershipStep
}

// Resource ownership follows stored relations to a real project or team. The closed map contains
// only Ent identifiers; neither a resource kind nor any request value can become a SQL identifier.
var resourceOwnership = map[iam.ResourceKind]ownershipPath{
	iam.ResourceSource:      {"project", []ownershipStep{{sourcedetail.Table, sourcedetail.FieldProjectID}, {projectdetail.Table, projectdetail.FieldID}}},
	iam.ResourceComment:     {"project", []ownershipStep{{commentdetail.Table, commentdetail.FieldProjectID}, {projectdetail.Table, projectdetail.FieldID}}},
	iam.ResourceTranslation: {"project", []ownershipStep{{translation.Table, translation.FieldSourceID}, {sourcedetail.Table, sourcedetail.FieldProjectID}, {projectdetail.Table, projectdetail.FieldID}}},
	iam.ResourcePage:        {"project", []ownershipStep{{page.Table, page.FieldProjectID}, {projectdetail.Table, projectdetail.FieldID}}},
	iam.ResourceProject:     {"project", []ownershipStep{{projectdetail.Table, projectdetail.FieldID}}},
	iam.ResourceProjectSet:  {"team", []ownershipStep{{projectset.Table, projectset.FieldTeamID}, {team.Table, team.FieldID}}},
	iam.ResourceTeam:        {"team", []ownershipStep{{team.Table, team.FieldID}}},
	iam.ResourceTermBase:    {"team", []ownershipStep{{termbase.Table, termbase.FieldProjectSetID}, {projectset.Table, projectset.FieldTeamID}, {team.Table, team.FieldID}}},
	iam.ResourceTerm:        {"team", []ownershipStep{{term.Table, term.FieldTermBaseID}, {termbase.Table, termbase.FieldProjectSetID}, {projectset.Table, projectset.FieldTeamID}, {team.Table, team.FieldID}}},
}

func NewAccessRepository(db *pgxpool.Pool) (*AccessRepository, error) {
	if db == nil {
		return nil, errors.New("access repository requires a database pool")
	}
	return &AccessRepository{db: db}, nil
}

// Resolve reports the stored owner of one resource. Related records are resolved in the same query,
// so a missing object or parent is not found rather than attached to an invented scope.
func (r *AccessRepository) Resolve(ctx context.Context, resource iam.Resource) (iam.Scope, error) {
	scope, err := r.resolve(ctx, resource)
	if err != nil {
		return iam.Scope{}, postgres.StorageError(err)
	}
	return scope, nil
}

func (r *AccessRepository) resolve(ctx context.Context, resource iam.Resource) (iam.Scope, error) {
	if resource.Kind == iam.ResourceRole {
		// Roles alone can belong directly to either authorization scope.
		row, err := postgres.ORM(r.db).Role.Query().
			Where(role.IDEQ(resource.ID)).
			Select(role.FieldTeamID, role.FieldProjectID).
			Only(ctx)
		if err != nil {
			return iam.Scope{}, err
		}
		switch {
		case row.TeamID != nil:
			return iam.Scope{Kind: "team", ID: *row.TeamID}, nil
		case row.ProjectID != nil:
			return iam.Scope{Kind: "project", ID: *row.ProjectID}, nil
		}
		return iam.Scope{}, &biz.Error{Code: biz.CodeInvalid, Message: "Role has no scope"}
	}
	path, ok := resourceOwnership[resource.Kind]
	if !ok {
		return iam.Scope{}, &biz.Error{Code: biz.CodeInvalid, Message: "Unsupported resource kind"}
	}
	current := postgres.Table(path.steps[0].table, "resource")
	query := entsql.Dialect(dialect.Postgres).Select().From(current).
		Where(entsql.EQ(current.C("id"), resource.ID))
	for i, next := range path.steps[1:] {
		parent := postgres.Table(next.table, next.table)
		query.Join(parent).On(current.C(path.steps[i].parent), parent.C("id"))
		current = parent
	}
	query.AppendSelectAs(current.C(path.steps[len(path.steps)-1].parent), "scope_id")
	row, err := postgres.EntOne[struct {
		ID int64 `db:"scope_id"`
	}](ctx, r.db, query)
	if err != nil {
		return iam.Scope{}, err
	}
	return iam.Scope{Kind: path.scope, ID: row.ID}, nil
}

// Grants reads all facts for one authorization decision in one statement. A project snapshot
// includes both its override and its actual team's relation, including revoked memberships.
// Permission inheritance and the final decision remain in the IAM business model.
func (r *AccessRepository) Grants(ctx context.Context, actorID int64, scope iam.Scope) (iam.GrantSnapshot, error) {
	member := entsql.Table(membership.Table).As("grant_member")
	member.SetDialect(dialect.Postgres)
	role := entsql.Table(roledetail.Table).As("grant_role")
	role.SetDialect(dialect.Postgres)
	query := entsql.Dialect(dialect.Postgres).Select()
	query.AppendSelectAs(member.C(membership.FieldID), "member_id")
	query.AppendSelect(member.C(membership.FieldProjectID), member.C(membership.FieldRoleID), member.C(membership.FieldActive))
	if scope.Kind == "project" {
		owner := entsql.Table(projectdetail.Table).As("grant_project")
		owner.SetDialect(dialect.Postgres)
		query.From(owner).LeftJoin(member).OnP(entsql.And(
			entsql.EQ(member.C(membership.FieldUserID), actorID),
			entsql.Or(
				entsql.ColumnsEQ(member.C(membership.FieldProjectID), owner.C(projectdetail.FieldID)),
				entsql.ColumnsEQ(member.C(membership.FieldTeamID), owner.C(projectdetail.FieldTeamID)),
			),
		)).Where(entsql.EQ(owner.C(projectdetail.FieldID), scope.ID))
	} else {
		query.From(member).Where(entsql.And(
			entsql.EQ(member.C(membership.FieldUserID), actorID),
			entsql.EQ(member.C(membership.FieldTeamID), scope.ID),
		))
	}
	query.LeftJoin(role).On(member.C(membership.FieldRoleID), role.C(roledetail.FieldID))
	query.AppendSelectAs(role.C(roledetail.FieldID), "resolved_role_id")
	query.AppendSelect(role.C(roledetail.FieldPermissions), role.C(roledetail.FieldManagementLevel))
	rows, err := postgres.EntMany[struct {
		MemberID        *int64   `db:"member_id"`
		ProjectID       *int64   `db:"project_id"`
		RoleID          *int64   `db:"role_id"`
		Active          *bool    `db:"active"`
		ResolvedRoleID  *int64   `db:"resolved_role_id"`
		Permissions     []string `db:"permissions"`
		ManagementLevel *int     `db:"management_level"`
	}](ctx, r.db, query)
	if err != nil {
		return iam.GrantSnapshot{}, postgres.StorageError(err)
	}
	if scope.Kind == "project" && len(rows) == 0 {
		return iam.GrantSnapshot{}, postgres.StorageError(pgx.ErrNoRows)
	}
	var snapshot iam.GrantSnapshot
	for _, row := range rows {
		if row.MemberID == nil {
			continue
		}
		if row.ResolvedRoleID == nil {
			return iam.GrantSnapshot{}, postgres.StorageError(fmt.Errorf("membership %d references role %d: %w", *row.MemberID, *row.RoleID, pgx.ErrNoRows))
		}
		grant := iam.Grant{Exists: true, Active: *row.Active, Permissions: row.Permissions, Level: *row.ManagementLevel}
		if scope.Kind == "project" && row.ProjectID == nil {
			snapshot.Team = grant
		} else {
			snapshot.Direct = grant
		}
	}
	return snapshot, nil
}
