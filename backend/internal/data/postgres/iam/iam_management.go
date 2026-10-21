package iam

import (
	"context"
	"errors"

	entsql "entgo.io/ent/dialect/sql"
	"github.com/jackc/pgx/v5/pgxpool"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/iam"
	"poncis/backend/internal/data/postgres"
	entmodel "poncis/backend/internal/data/postgres/ent"
	"poncis/backend/internal/data/postgres/ent/membership"
	"poncis/backend/internal/data/postgres/ent/projectdetail"
	"poncis/backend/internal/data/postgres/ent/projectuseredit"
	"poncis/backend/internal/data/postgres/ent/role"
	"poncis/backend/internal/data/postgres/ent/roledetail"
	"poncis/backend/internal/data/postgres/ent/user"
)

type ManagementRepository struct{ db *pgxpool.Pool }

var _ iam.ManagementReader = (*ManagementRepository)(nil)

func NewManagementRepository(db *pgxpool.Pool) (*ManagementRepository, error) {
	if db == nil {
		return nil, errors.New("management repository requires a database pool")
	}
	return &ManagementRepository{db: db}, nil
}

// roleValue projects one role. The physical table no longer stores a scope column: the one parent
// column a role carries decides both the kind and the identifier of the business scope.
func roleValue(row *entmodel.RoleDetail) iam.Role {
	scope := iam.Scope{}
	switch {
	case row.TeamID != nil:
		scope = iam.Scope{Kind: "team", ID: *row.TeamID}
	case row.ProjectID != nil:
		scope = iam.Scope{Kind: "project", ID: *row.ProjectID}
	}
	return iam.Role{
		ID:              row.ID,
		Scope:           scope,
		TemplateCode:    row.TemplateCode,
		Name:            row.Name,
		Permissions:     append([]string{}, row.Permissions...),
		ManagementLevel: row.ManagementLevel,
		Version:         row.Version,
	}
}

// membershipValue projects one membership the same way: exactly one parent column is set.
func membershipValue(row *entmodel.Membership) iam.Membership {
	scope := iam.Scope{}
	switch {
	case row.TeamID != nil:
		scope = iam.Scope{Kind: "team", ID: *row.TeamID}
	case row.ProjectID != nil:
		scope = iam.Scope{Kind: "project", ID: *row.ProjectID}
	}
	return iam.Membership{
		ID:      row.ID,
		UserID:  row.UserID,
		RoleID:  row.RoleID,
		Scope:   scope,
		Active:  row.Active,
		Version: row.Version,
	}
}

// Roles lists the roles of one scope, lowest management level first, with the identifier as the
// tie breaker. An existing scope without roles is an empty list.
func (r *ManagementRepository) Roles(ctx context.Context, scope iam.Scope) ([]iam.Role, error) {
	query := postgres.ORM(r.db).RoleDetail.Query().
		Order(roledetail.ByManagementLevel(), roledetail.ByID())
	if scope.Kind == "team" {
		query = query.Where(roledetail.TeamIDEQ(scope.ID))
	} else {
		query = query.Where(roledetail.ProjectIDEQ(scope.ID))
	}
	rows, err := query.All(ctx)
	if err != nil {
		return nil, postgres.StorageError(err)
	}
	values := make([]iam.Role, 0, len(rows))
	for _, row := range rows {
		values = append(values, roleValue(row))
	}
	return values, nil
}

// Members lists the memberships of one scope by ascending identifier, using the same total order as
// its cursor.
func (r *ManagementRepository) Members(ctx context.Context, scope iam.Scope, page biz.Page) ([]iam.Membership, error) {
	query := postgres.ORM(r.db).Membership.Query().Order(membership.ByID()).Limit(page.Limit)
	if page.After != 0 {
		query = query.Where(membership.IDGT(page.After))
	}
	if scope.Kind == "team" {
		query = query.Where(membership.TeamIDEQ(scope.ID))
	} else {
		query = query.Where(membership.ProjectIDEQ(scope.ID))
	}
	rows, err := query.All(ctx)
	if err != nil {
		return nil, postgres.StorageError(err)
	}
	values := make([]iam.Membership, 0, len(rows))
	for _, row := range rows {
		values = append(values, membershipValue(row))
	}
	return values, nil
}

// OwnMembership reads the viewer's own relation to one scope. Having none is an ordinary answer,
// because a scope can also be reached through a team; only real storage failures are errors.
func (r *ManagementRepository) OwnMembership(ctx context.Context, scope iam.Scope, viewer int64) (*iam.Membership, error) {
	query := postgres.ORM(r.db).Membership.Query().
		Where(membership.UserIDEQ(viewer))
	if scope.Kind == "team" {
		query = query.Where(membership.TeamIDEQ(scope.ID))
	} else {
		query = query.Where(membership.ProjectIDEQ(scope.ID))
	}
	row, err := query.Only(ctx)
	if err != nil {
		if entmodel.IsNotFound(err) {
			return nil, nil
		}
		return nil, postgres.StorageError(err)
	}
	value := membershipValue(row)
	return &value, nil
}

// Profiles lists member identity fields in one authorized scope, revoked members included, ordered
// by account identifier. The correlated membership check excludes accounts from other scopes.
func (r *ManagementRepository) Profiles(ctx context.Context, scope iam.Scope) ([]iam.MemberProfile, error) {
	rows, err := postgres.ORM(r.db).User.Query().
		Where(func(s *entsql.Selector) {
			held := postgres.EntSelect(membership.Table, membership.FieldID)
			held.Where(entsql.ColumnsEQ(held.C(membership.FieldUserID), s.C(user.FieldID)))
			if scope.Kind == "team" {
				held.Where(entsql.EQ(held.C(membership.FieldTeamID), scope.ID))
			} else {
				held.Where(entsql.EQ(held.C(membership.FieldProjectID), scope.ID))
			}
			s.Where(entsql.Exists(held))
		}).
		Select(user.FieldID, user.FieldName, user.FieldEmail, user.FieldDisabled, user.FieldIsPlaceholder).
		Order(user.ByID()).
		All(ctx)
	if err != nil {
		return nil, postgres.StorageError(err)
	}
	values := make([]iam.MemberProfile, 0, len(rows))
	for _, row := range rows {
		values = append(values, iam.MemberProfile{
			ID:            row.ID,
			Name:          row.Name,
			Email:         row.Email,
			Disabled:      row.Disabled,
			IsPlaceholder: row.IsPlaceholder,
		})
	}
	return values, nil
}

// contributorRow reads only the public profile and role context of one ledger account. The stored
// edit time stays a millisecond value until it becomes a business time, and nullable project fields
// preserve an absent override instead of inventing a membership for team access.
type contributorRow struct {
	UserID          int64   `db:"user_id"`
	Name            string  `db:"name"`
	Email           string  `db:"email"`
	Disabled        bool    `db:"disabled"`
	IsPlaceholder   bool    `db:"is_placeholder"`
	LastEditedAt    int64   `db:"last_edited_at"`
	ProjectMemberID *int64  `db:"project_member_id"`
	ProjectRoleID   *int64  `db:"project_role_id"`
	ProjectActive   *bool   `db:"project_active"`
	ProjectVersion  *int64  `db:"project_version"`
	ProjectRoleName *string `db:"project_role_name"`
	TeamRoleName    *string `db:"team_role_name"`
	TeamActive      *bool   `db:"team_active"`
}

func contributorQuery(projectID int64) *entsql.Selector {
	query := postgres.EntSelect(projectuseredit.Table)
	account := entsql.Table(user.Table).As("contributor")
	chapter := entsql.Table(projectdetail.Table).As("chapter")
	projectMember := entsql.Table(membership.Table).As("project_member")
	teamMember := entsql.Table(membership.Table).As("team_member")
	projectRole := entsql.Table(role.Table).As("project_role")
	teamRole := entsql.Table(role.Table).As("team_role")
	query.Join(account).On(query.C(projectuseredit.FieldUserID), account.C(user.FieldID))
	query.Join(chapter).On(query.C(projectuseredit.FieldProjectID), chapter.C(projectdetail.FieldID))
	query.LeftJoin(projectMember).OnP(entsql.And(
		entsql.ColumnsEQ(projectMember.C(membership.FieldUserID), query.C(projectuseredit.FieldUserID)),
		entsql.ColumnsEQ(projectMember.C(membership.FieldProjectID), query.C(projectuseredit.FieldProjectID)),
	))
	query.LeftJoin(teamMember).OnP(entsql.And(
		entsql.ColumnsEQ(teamMember.C(membership.FieldUserID), query.C(projectuseredit.FieldUserID)),
		entsql.ColumnsEQ(teamMember.C(membership.FieldTeamID), chapter.C(projectdetail.FieldTeamID)),
	))
	query.LeftJoin(projectRole).On(projectMember.C(membership.FieldRoleID), projectRole.C(role.FieldID))
	query.LeftJoin(teamRole).On(teamMember.C(membership.FieldRoleID), teamRole.C(role.FieldID))
	query.Select(query.C(projectuseredit.FieldUserID), query.C(projectuseredit.FieldLastEditedAt),
		account.C(user.FieldName), account.C(user.FieldEmail), account.C(user.FieldDisabled), account.C(user.FieldIsPlaceholder))
	query.AppendSelectAs(projectMember.C(membership.FieldID), "project_member_id")
	query.AppendSelectAs(projectMember.C(membership.FieldRoleID), "project_role_id")
	query.AppendSelectAs(projectMember.C(membership.FieldActive), "project_active")
	query.AppendSelectAs(projectMember.C(membership.FieldVersion), "project_version")
	query.AppendSelectAs(projectRole.C(role.FieldName), "project_role_name")
	query.AppendSelectAs(teamRole.C(role.FieldName), "team_role_name")
	query.AppendSelectAs(teamMember.C(membership.FieldActive), "team_active")
	query.Where(entsql.EQ(query.C(projectuseredit.FieldProjectID), projectID))
	query.OrderBy(query.C(projectuseredit.FieldUserID))
	return query
}

func contributorValue(row contributorRow, projectID int64) iam.Contributor {
	value := iam.Contributor{
		UserID: row.UserID, Name: row.Name, Email: row.Email, Disabled: row.Disabled,
		IsPlaceholder: row.IsPlaceholder, LastEditedAt: postgres.Time(row.LastEditedAt),
		TeamActive: row.TeamActive != nil && *row.TeamActive,
	}
	if value.TeamActive && row.ProjectActive != nil && *row.ProjectActive && row.ProjectRoleName != nil {
		value.RoleName = *row.ProjectRoleName
	} else if row.TeamRoleName != nil {
		value.RoleName = *row.TeamRoleName
	}
	if row.ProjectMemberID != nil {
		value.Membership = &iam.Membership{
			ID: *row.ProjectMemberID, UserID: row.UserID, RoleID: *row.ProjectRoleID,
			Scope:  iam.Scope{Kind: "project", ID: projectID},
			Active: *row.ProjectActive, Version: *row.ProjectVersion,
		}
	}
	return value
}

// Contributors names only accounts with committed edit facts in this exact project. Memberships
// are left joins for display and override management, never a filter or a new grant.
func (r *ManagementRepository) Contributors(ctx context.Context, projectID int64) ([]iam.Contributor, error) {
	rows, err := postgres.EntMany[contributorRow](ctx, r.db, contributorQuery(projectID))
	if err != nil {
		return nil, postgres.StorageError(err)
	}
	values := make([]iam.Contributor, 0, len(rows))
	for _, row := range rows {
		values = append(values, contributorValue(row, projectID))
	}
	return values, nil
}
