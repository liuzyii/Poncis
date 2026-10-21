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

func NewAccessRepository(db *pgxpool.Pool) (*AccessRepository, error) {
	if db == nil {
		return nil, errors.New("access repository requires a database pool")
	}
	return &AccessRepository{db: db}, nil
}

// Resolve reports the scope that really owns a resource; a missing row is not found, and a purely
// personal asset is refused rather than attached to an invented project.
func (r *AccessRepository) Resolve(ctx context.Context, resource iam.Resource) (iam.Scope, error) {
	scope, err := r.resolve(ctx, resource)
	if err != nil {
		return iam.Scope{}, postgres.StorageError(err)
	}
	return scope, nil
}

// resolve reads the ownership of one resource. Every branch names the resource it reads; no table
// name ever comes from the request.
func (r *AccessRepository) resolve(ctx context.Context, resource iam.Resource) (iam.Scope, error) {
	client := postgres.ORM(r.db)
	switch resource.Kind {
	case iam.ResourceSource:
		// A line has no stored project column; its project is the page's project, which the
		// detail view derives.
		row, err := client.SourceDetail.Query().Where(sourcedetail.IDEQ(resource.ID)).Select(sourcedetail.FieldProjectID).Only(ctx)
		if err != nil {
			return iam.Scope{}, err
		}
		return iam.Scope{Kind: "project", ID: row.ProjectID}, nil
	case iam.ResourceComment:
		// A note belongs to the project of the page its source belongs to; the detail view
		// derives that ownership through the source and its page.
		row, err := client.CommentDetail.Query().Where(commentdetail.IDEQ(resource.ID)).Select(commentdetail.FieldProjectID).Only(ctx)
		if err != nil {
			return iam.Scope{}, err
		}
		return iam.Scope{Kind: "project", ID: row.ProjectID}, nil
	case iam.ResourceTranslation:
		// A saved translation is one append-only record; its project comes from the source it
		// belongs to, never from a copied project column.
		row, err := client.Translation.Query().Where(translation.IDEQ(resource.ID)).Select(translation.FieldSourceID).Only(ctx)
		if err != nil {
			return iam.Scope{}, err
		}
		original, err := client.SourceDetail.Query().Where(sourcedetail.IDEQ(row.SourceID)).Select(sourcedetail.FieldProjectID).Only(ctx)
		if err != nil {
			return iam.Scope{}, err
		}
		return iam.Scope{Kind: "project", ID: original.ProjectID}, nil
	case iam.ResourcePage:
		row, err := client.Page.Query().Where(page.IDEQ(resource.ID)).Select(page.FieldProjectID).Only(ctx)
		if err != nil {
			return iam.Scope{}, err
		}
		return iam.Scope{Kind: "project", ID: row.ProjectID}, nil
	case iam.ResourceProjectSet:
		row, err := client.ProjectSet.Query().Where(projectset.IDEQ(resource.ID)).Select(projectset.FieldTeamID).Only(ctx)
		if err != nil {
			return iam.Scope{}, err
		}
		return iam.Scope{Kind: "team", ID: row.TeamID}, nil
	case iam.ResourceTeam:
		// A team names itself; the row must really exist.
		row, err := client.Team.Query().Where(team.IDEQ(resource.ID)).Select(team.FieldID).Only(ctx)
		if err != nil {
			return iam.Scope{}, err
		}
		return iam.Scope{Kind: "team", ID: row.ID}, nil
	case iam.ResourceRole:
		// A role carries exactly one parent column, and that parent is the scope that owns it.
		row, err := client.Role.Query().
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
	case iam.ResourceProject:
		// A project names itself; the row must really exist.
		row, err := client.ProjectDetail.Query().Where(projectdetail.IDEQ(resource.ID)).Select(projectdetail.FieldID).Only(ctx)
		if err != nil {
			return iam.Scope{}, err
		}
		return iam.Scope{Kind: "project", ID: row.ID}, nil
	case iam.ResourceTermBase:
		row, err := client.TermBase.Query().Where(termbase.IDEQ(resource.ID)).Select(termbase.FieldProjectSetID).Only(ctx)
		if err != nil {
			return iam.Scope{}, err
		}
		return r.workScope(ctx, row.ProjectSetID)
	case iam.ResourceTerm:
		row, err := client.Term.Query().Where(term.IDEQ(resource.ID)).Select(term.FieldTermBaseID).Only(ctx)
		if err != nil {
			return iam.Scope{}, err
		}
		base, err := client.TermBase.Query().Where(termbase.IDEQ(row.TermBaseID)).Select(termbase.FieldProjectSetID).Only(ctx)
		if err != nil {
			return iam.Scope{}, err
		}
		return r.workScope(ctx, base.ProjectSetID)
	default:
		return iam.Scope{}, &biz.Error{Code: biz.CodeInvalid, Message: "Unsupported resource kind"}
	}
}

// workScope turns a work into the team that owns it.
func (r *AccessRepository) workScope(ctx context.Context, projectSetID int64) (iam.Scope, error) {
	row, err := postgres.ORM(r.db).ProjectSet.Query().
		Where(projectset.IDEQ(projectSetID)).
		Select(projectset.FieldTeamID).
		Only(ctx)
	if err != nil {
		return iam.Scope{}, err
	}
	return iam.Scope{Kind: "team", ID: row.TeamID}, nil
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
