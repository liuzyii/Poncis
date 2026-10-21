package iam

import (
	"context"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/jackc/pgx/v5"

	"poncis/backend/internal/biz/iam"
	"poncis/backend/internal/data/postgres"
	"poncis/backend/internal/data/postgres/ent/rolepermission"
)

type scopeInitializer struct {
	tx    pgx.Tx
	scope iam.Scope
}

var _ iam.Initializer = (*scopeInitializer)(nil)

// NewScopeInitializer joins IAM initialization to an owning domain's existing transaction.
func NewScopeInitializer(tx pgx.Tx, scope iam.Scope) iam.Initializer {
	return &scopeInitializer{tx: tx, scope: scope}
}

func (w *scopeInitializer) Scope() iam.Scope { return w.scope }

// CreateTemplate writes one default role of this scope with its permissions in the same transaction.
// The role is brand new, so its permissions are inserted directly, and a duplicate is a real fault.
func (w *scopeInitializer) CreateTemplate(ctx context.Context, template iam.RoleTemplate) (int64, error) {
	client := postgres.ORM(w.tx)
	// The database owns defaults; only the mapped columns are written. The parent column is the
	// single source of the role scope.
	create := client.Role.Create().
		SetTemplateCode(template.Code).
		SetName(template.Name).
		SetManagementLevel(template.Level)
	if w.scope.Kind == "team" {
		create = create.SetTeamID(w.scope.ID)
	} else {
		create = create.SetProjectID(w.scope.ID)
	}
	row, err := create.Save(ctx)
	if err != nil {
		return 0, err
	}
	roleID := row.ID
	if err := insertRolePermissions(ctx, w.tx, roleID, template.Permissions); err != nil {
		return 0, err
	}
	return roleID, nil
}

// AssignCreator gives the creating account one active membership with the creator role of this
// scope. Exactly one parent column is written.
func (w *scopeInitializer) AssignCreator(ctx context.Context, userID int64, roleID int64) error {
	create := postgres.ORM(w.tx).Membership.Create().
		SetUserID(userID).
		SetRoleID(roleID).
		SetActive(true)
	if w.scope.Kind == "team" {
		create = create.SetTeamID(w.scope.ID)
	} else {
		create = create.SetProjectID(w.scope.ID)
	}
	return create.Exec(ctx)
}

// insertRolePermissions is shared by template initialization and role management.
// Permissions have already been validated and deduplicated by IAM.
func insertRolePermissions(ctx context.Context, tx pgx.Tx, id int64, permissions []string) error {
	if len(permissions) == 0 {
		return nil
	}
	insert := entsql.Dialect(dialect.Postgres).
		Insert(rolepermission.Table).
		Columns(rolepermission.FieldRoleID, rolepermission.FieldPermission)
	for _, permission := range permissions {
		insert.Values(id, permission)
	}
	_, err := postgres.EntExec(ctx, tx, insert)
	return err
}
