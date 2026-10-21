package iam

import (
	"context"
	"strconv"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/jackc/pgx/v5"

	"poncis/backend/internal/biz/iam"
	"poncis/backend/internal/data/postgres"
	entmodel "poncis/backend/internal/data/postgres/ent"
	"poncis/backend/internal/data/postgres/ent/membership"
	"poncis/backend/internal/data/postgres/ent/membershiprequest"
	"poncis/backend/internal/data/postgres/ent/project"
	"poncis/backend/internal/data/postgres/ent/projectdetail"
	"poncis/backend/internal/data/postgres/ent/projectset"
	"poncis/backend/internal/data/postgres/ent/role"
	"poncis/backend/internal/data/postgres/ent/roledetail"
	"poncis/backend/internal/data/postgres/ent/rolepermission"
	"poncis/backend/internal/data/postgres/ent/team"
	"poncis/backend/internal/data/postgres/ent/user"
)

type managementWriter struct {
	tx    pgx.Tx
	scope iam.Scope
}

var _ iam.ManagementCommands = (*ManagementRepository)(nil)
var _ iam.ManagementWriter = (*managementWriter)(nil)

// WithinScope runs one management command in a real transaction. The advisory lock serializes role
// and membership commands of one scope, pending invitations and applications take the same lock,
// and the scope row itself must exist before anything is written.
func (r *ManagementRepository) WithinScope(ctx context.Context, scope iam.Scope, command func(iam.ManagementWriter) error) error {
	return postgres.StorageError(postgres.InTx(ctx, r.db, func(tx pgx.Tx) error {
		writer, err := newManagementWriter(ctx, tx, scope)
		if err != nil {
			return err
		}
		return command(writer)
	}))
}

// Management and team request commands share the same serialization boundary. Keeping the lock
// and scope existence check here prevents their transactions from acquiring different lock orders.
func newManagementWriter(ctx context.Context, tx pgx.Tx, scope iam.Scope) (*managementWriter, error) {
	if err := postgres.AdvisoryLock(ctx, tx, "iam:"+scope.Kind+":"+strconv.FormatInt(scope.ID, 10)); err != nil {
		return nil, err
	}
	client := postgres.ORM(tx)
	if scope.Kind == "team" {
		if _, err := client.Team.Query().Where(team.IDEQ(scope.ID)).Select(team.FieldID).Only(ctx); err != nil {
			return nil, err
		}
	} else if _, err := client.Project.Query().Where(project.IDEQ(scope.ID)).Select(project.FieldID).Only(ctx); err != nil {
		return nil, err
	}
	return &managementWriter{tx: tx, scope: scope}, nil
}

func (w *managementWriter) Scope() iam.Scope { return w.scope }

// Role locks the physical role row of this scope first, then reads the view that carries its
// permissions. A role of another scope is not found here.
func (w *managementWriter) Role(ctx context.Context, id int64) (iam.Role, error) {
	client := postgres.ORM(w.tx)
	lock := client.Role.Query().Where(role.IDEQ(id))
	if w.scope.Kind == "team" {
		lock = lock.Where(role.TeamIDEQ(w.scope.ID))
	} else {
		lock = lock.Where(role.ProjectIDEQ(w.scope.ID))
	}
	if _, err := lock.ForUpdate().Only(ctx); err != nil {
		return iam.Role{}, err
	}
	row, err := client.RoleDetail.Query().Where(roledetail.IDEQ(id)).Only(ctx)
	if err != nil {
		return iam.Role{}, err
	}
	return roleValue(row), nil
}

// Member locks this scope's relation of one account. Having no relation is nil rather than an error.
func (w *managementWriter) Member(ctx context.Context, userID int64) (*iam.Membership, error) {
	query := postgres.ORM(w.tx).Membership.Query().Where(membership.UserIDEQ(userID))
	if w.scope.Kind == "team" {
		query = query.Where(membership.TeamIDEQ(w.scope.ID))
	} else {
		query = query.Where(membership.ProjectIDEQ(w.scope.ID))
	}
	row, err := query.ForUpdate().Only(ctx)
	if err != nil {
		if entmodel.IsNotFound(err) {
			return nil, nil
		}
		return nil, err
	}
	value := membershipValue(row)
	return &value, nil
}

// User loads only the account state that decides membership eligibility, never password material.
func (w *managementWriter) User(ctx context.Context, id int64) (iam.MembershipSubject, error) {
	row, err := postgres.ORM(w.tx).User.Query().
		Where(user.IDEQ(id)).
		Select(user.FieldID, user.FieldDisabled, user.FieldIsPlaceholder, user.FieldNeedsReset).
		ForShare().
		Only(ctx)
	if err != nil {
		return iam.MembershipSubject{}, err
	}
	return iam.MembershipSubject{ID: row.ID, Disabled: row.Disabled, IsPlaceholder: row.IsPlaceholder, NeedsReset: row.NeedsReset}, nil
}

// RoleInUse reports any relation that still names the role, revoked ones included.
func (w *managementWriter) RoleInUse(ctx context.Context, id int64) (bool, error) {
	return postgres.ORM(w.tx).Membership.Query().Where(membership.RoleIDEQ(id)).Exist(ctx)
}

// PendingRoleRequests reports an open application or invitation that still promises the role.
func (w *managementWriter) PendingRoleRequests(ctx context.Context, id int64) (bool, error) {
	return postgres.ORM(w.tx).MembershipRequest.Query().
		Where(membershiprequest.RoleIDEQ(id), membershiprequest.StatusEQ("pending")).
		Exist(ctx)
}

// OwnsChapter reports whether the account is the active creator of any project of this team. The
// project's work names the team, and the project view names the project's creator role.
func (w *managementWriter) OwnsChapter(ctx context.Context, userID int64) (bool, error) {
	held := postgres.EntSelect(membership.Table, membership.FieldID)
	held.Where(entsql.And(
		entsql.EQ(held.C(membership.FieldUserID), userID),
		entsql.EQ(held.C(membership.FieldActive), true),
	))
	creatorRole := postgres.EntSelect(role.Table, role.FieldID)
	creatorRole.Where(entsql.And(
		entsql.ColumnsEQ(creatorRole.C(role.FieldID), held.C(membership.FieldRoleID)),
		entsql.EQ(creatorRole.C(role.FieldTemplateCode), "creator"),
	))
	inTeam := postgres.EntSelect(projectdetail.Table, projectdetail.FieldID)
	inTeam.Where(entsql.And(
		entsql.ColumnsEQ(inTeam.C(projectdetail.FieldID), held.C(membership.FieldProjectID)),
		entsql.EQ(inTeam.C(projectdetail.FieldTeamID), w.scope.ID),
	))
	// The held membership itself carries both conditions: its role must be a creator role and its
	// project must belong to this team. One row decides.
	held.Where(entsql.And(entsql.Exists(creatorRole), entsql.Exists(inTeam)))
	rows, err := postgres.EntMany[entmodel.Membership](ctx, w.tx, held.Limit(1))
	if err != nil {
		return false, err
	}
	return len(rows) > 0, nil
}

// CreateRole stores one new role of this scope and its permissions; the role is brand new, so its
// permission rows are inserted directly.
func (w *managementWriter) CreateRole(ctx context.Context, in iam.RoleDraft) (iam.Role, error) {
	client := postgres.ORM(w.tx)
	// The database owns defaults and triggers; only the mapped columns are written. The scope is
	// derived from the parent column, so no separate scope value is stored.
	create := client.Role.Create().
		SetName(in.Name).
		SetManagementLevel(in.ManagementLevel)
	if w.scope.Kind == "team" {
		create = create.SetTeamID(w.scope.ID)
	} else {
		create = create.SetProjectID(w.scope.ID)
	}
	created, err := create.Save(ctx)
	if err != nil {
		return iam.Role{}, err
	}
	id := created.ID
	if err := insertRolePermissions(ctx, w.tx, id, in.Permissions); err != nil {
		return iam.Role{}, err
	}
	row, err := client.RoleDetail.Query().Where(roledetail.IDEQ(id)).Only(ctx)
	if err != nil {
		return iam.Role{}, err
	}
	return roleValue(row), nil
}

// StoreRole advances the stored role and replaces its permissions wholesale.
func (w *managementWriter) StoreRole(ctx context.Context, value iam.Role) (iam.Role, error) {
	client := postgres.ORM(w.tx)
	if err := client.Role.UpdateOneID(value.ID).
		SetName(value.Name).
		SetManagementLevel(value.ManagementLevel).
		AddVersion(1).
		Exec(ctx); err != nil {
		return iam.Role{}, err
	}
	if _, err := postgres.EntExec(ctx, w.tx, entsql.Dialect(dialect.Postgres).
		Delete(rolepermission.Table).
		Where(entsql.EQ(rolepermission.FieldRoleID, value.ID))); err != nil {
		return iam.Role{}, err
	}
	if err := insertRolePermissions(ctx, w.tx, value.ID, value.Permissions); err != nil {
		return iam.Role{}, err
	}
	row, err := client.RoleDetail.Query().Where(roledetail.IDEQ(value.ID)).Only(ctx)
	if err != nil {
		return iam.Role{}, err
	}
	return roleValue(row), nil
}

// DeleteRole removes one role row; the caller already proved nothing references it.
func (w *managementWriter) DeleteRole(ctx context.Context, value iam.Role) error {
	return postgres.ORM(w.tx).Role.DeleteOneID(value.ID).Exec(ctx)
}

// StoreMember creates the relation or updates the existing one explicitly, so no upsert hides a
// conflict and an existing relation advances its version once. Removing a team relation releases
// its project overrides just as leaving that team does.
func (w *managementWriter) StoreMember(ctx context.Context, userID int64, roleID int64, active bool, current *iam.Membership) (iam.Membership, error) {
	client := postgres.ORM(w.tx)
	if current == nil {
		create := client.Membership.Create().
			SetUserID(userID).
			SetRoleID(roleID).
			SetActive(active)
		if w.scope.Kind == "team" {
			create = create.SetTeamID(w.scope.ID)
		} else {
			create = create.SetProjectID(w.scope.ID)
		}
		row, err := create.Save(ctx)
		if err != nil {
			return iam.Membership{}, err
		}
		row, err = client.Membership.Query().Where(membership.IDEQ(row.ID)).Only(ctx)
		if err != nil {
			return iam.Membership{}, err
		}
		return membershipValue(row), nil
	}
	row, err := client.Membership.UpdateOneID(current.ID).
		SetRoleID(roleID).
		SetActive(active).
		AddVersion(1).
		Save(ctx)
	if err != nil {
		return iam.Membership{}, err
	}
	if w.scope.Kind == "team" && !active {
		if err := w.deactivateProjectMembers(ctx, userID); err != nil {
			return iam.Membership{}, err
		}
	}
	return membershipValue(row), nil
}

// Deactivate revokes the caller's own relation. Leaving a team also releases their explicit roles in
// that team's projects in one statement; other teams and all content stay untouched.
func (w *managementWriter) Deactivate(ctx context.Context, value iam.Membership) error {
	client := postgres.ORM(w.tx)
	if err := client.Membership.UpdateOneID(value.ID).
		SetActive(false).
		AddVersion(1).
		Exec(ctx); err != nil {
		return err
	}
	if w.scope.Kind != "team" {
		return nil
	}
	return w.deactivateProjectMembers(ctx, value.UserID)
}

// deactivateProjectMembers revokes only active project overrides in this writer's team.
func (w *managementWriter) deactivateProjectMembers(ctx context.Context, userID int64) error {
	target := entsql.Table(membership.Table)
	// The projection is named through this selector's own table instance: a bare "id" would be
	// ambiguous once project_sets is joined in.
	projectTable := entsql.Table(project.Table)
	projects := entsql.Dialect(dialect.Postgres).Select(projectTable.C(project.FieldID)).From(projectTable)
	workSets := entsql.Table(projectset.Table)
	projects.Join(workSets)
	projects.OnP(entsql.ColumnsEQ(workSets.C(projectset.FieldID), projects.C(project.FieldProjectSetID)))
	projects.Where(entsql.And(
		entsql.EQ(workSets.C(projectset.FieldTeamID), w.scope.ID),
		entsql.ColumnsEQ(projects.C(project.FieldID), target.C(membership.FieldProjectID)),
	))
	_, err := postgres.EntExec(ctx, w.tx, entsql.Dialect(dialect.Postgres).
		Update(membership.Table).
		Set(membership.FieldActive, false).
		Add(membership.FieldVersion, 1).
		Where(entsql.And(
			entsql.EQ(target.C(membership.FieldUserID), userID),
			entsql.EQ(target.C(membership.FieldActive), true),
			entsql.Exists(projects),
		)))
	return err
}

// Notify publishes one notification to this scope's project; both call sites are project scoped.
func (w *managementWriter) Notify(ctx context.Context, id int64, kind string) error {
	return postgres.Notify(ctx, w.tx, w.scope.ID, id, kind)
}
