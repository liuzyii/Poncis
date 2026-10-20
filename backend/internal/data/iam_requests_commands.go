package data

import (
	"context"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/jackc/pgx/v5"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/iam"
	"poncis/backend/internal/data/ent/membershiprequest"
	"poncis/backend/internal/data/ent/membershiprequestdetail"
	"poncis/backend/internal/data/ent/roledetail"
	"poncis/backend/internal/data/ent/team"
	"poncis/backend/internal/data/ent/user"
	"poncis/backend/internal/data/postgres"
)

// The management writer binds existing role/member operations to this same actual transaction.
type requestWriter struct {
	*managementWriter
	now time.Time
}

var _ iam.RequestWriter = (*requestWriter)(nil)
var _ iam.RequestCommands = (*RequestRepository)(nil)

func (w *requestWriter) Now() time.Time { return w.now }

// DefaultReaderRole binds application acceptance to this team's ordinary reader preset.
func (w *requestWriter) DefaultReaderRole(ctx context.Context) (iam.Role, error) {
	row, err := postgres.ORM(w.tx).RoleDetail.Query().
		Where(roledetail.TeamIDEQ(w.scope.ID), roledetail.TemplateCodeEQ("reader")).Only(ctx)
	if err != nil {
		return iam.Role{}, err
	}
	return roleValue(row), nil
}

// requestHost reads the smallest projection of one join target on any handle, so the reader and the
// request transaction share one query.
func requestHost(ctx context.Context, db postgres.DBTX, scope iam.Scope) (iam.JoinHost, error) {
	if err := iam.ValidateJoinScope(scope); err != nil {
		return iam.JoinHost{}, err
	}
	row, err := postgres.ORM(db).Team.Query().
		Where(team.IDEQ(scope.ID)).
		Select(team.FieldID, team.FieldName).
		Only(ctx)
	if err != nil {
		return iam.JoinHost{}, err
	}
	return iam.JoinHost{Scope: scope, TeamID: scope.ID, Name: row.Name}, nil
}

// requestSettings reads the team's policy on any handle. The team row is the single source of
// truth, so its ordinary version is the join settings version.
func requestSettings(ctx context.Context, db postgres.DBTX, scope iam.Scope) (iam.JoinSettings, error) {
	if err := iam.ValidateJoinScope(scope); err != nil {
		return iam.JoinSettings{}, err
	}
	row, err := postgres.ORM(db).Team.Query().
		Where(team.IDEQ(scope.ID)).
		Select(team.FieldJoinPolicy, team.FieldVersion).
		Only(ctx)
	if err != nil {
		return iam.JoinSettings{}, err
	}
	return iam.JoinSettings{Scope: scope, Policy: row.JoinPolicy, Version: row.Version}, nil
}

// readRequest reads the public detail of one team request on any handle.
func readRequest(ctx context.Context, db postgres.DBTX, id int64) (iam.MembershipRequest, error) {
	row, err := postgres.ORM(db).MembershipRequestDetail.Query().
		Where(membershiprequestdetail.IDEQ(id)).
		Only(ctx)
	if err != nil {
		return iam.MembershipRequest{}, err
	}
	return membershipRequestValue(row), nil
}

// WithinRequest runs one team request command in a real transaction, with the team's management
// lock and database clock bound for the command.
func (r *RequestRepository) WithinRequest(ctx context.Context, scope iam.Scope, command func(iam.RequestWriter) error) error {
	if err := iam.ValidateJoinScope(scope); err != nil {
		return err
	}
	return storageError(postgres.InTx(ctx, r.db, func(tx pgx.Tx) error {
		writer, err := newManagementWriter(ctx, tx, scope)
		if err != nil {
			return err
		}
		nowMillis, err := postgres.Eval[int64](ctx, tx, postgres.Call(postgres.NowMillis))
		if err != nil {
			return err
		}
		return command(&requestWriter{
			managementWriter: writer,
			now:              postgres.Time(nowMillis),
		})
	}))
}

// Settings reads the current policy inside the transaction.
func (w *requestWriter) Settings(ctx context.Context) (iam.JoinSettings, error) {
	row, err := postgres.ORM(w.tx).Team.Query().Where(team.IDEQ(w.scope.ID)).ForUpdate().Only(ctx)
	if err != nil {
		return iam.JoinSettings{}, err
	}
	return iam.JoinSettings{Scope: w.scope, Policy: row.JoinPolicy, Version: row.Version}, nil
}

// StoreSettings advances the team's own policy and version. One row is the only source of truth;
// there is no separate settings identity to create.
func (w *requestWriter) StoreSettings(ctx context.Context, value iam.JoinSettings) (iam.JoinSettings, error) {
	row, err := postgres.ORM(w.tx).Team.UpdateOneID(w.scope.ID).
		SetJoinPolicy(value.Policy).
		AddVersion(1).
		Save(ctx)
	if err != nil {
		return iam.JoinSettings{}, err
	}
	return iam.JoinSettings{Scope: w.scope, Policy: row.JoinPolicy, Version: row.Version}, nil
}

// Subject reads the public state of one account; credentials are never selected.
func (w *requestWriter) Subject(ctx context.Context, userID int64) (iam.MembershipSubject, error) {
	return w.User(ctx, userID)
}

// Grantor reads the original inviter's current authority in this very transaction: public state and
// one grant snapshot, never credentials and never the pool. An administrator holds the scope's own
// set, so no role is read for them.
func (w *requestWriter) Grantor(ctx context.Context, userID int64) (iam.RequestGrantor, error) {
	row, err := postgres.ORM(w.tx).User.Query().
		Where(user.IDEQ(userID)).
		Select(user.FieldID, user.FieldDisabled, user.FieldIsPlaceholder, user.FieldNeedsReset, user.FieldAdmin).
		ForShare().
		Only(ctx)
	if err != nil {
		return iam.RequestGrantor{}, err
	}
	subject := iam.MembershipSubject{
		ID:            row.ID,
		Disabled:      row.Disabled,
		IsPlaceholder: row.IsPlaceholder,
		NeedsReset:    row.NeedsReset,
	}
	if row.Admin {
		return iam.RequestGrantor{Subject: subject, Admin: true}, nil
	}
	grants, err := (&AccessRepository{db: w.tx}).grants(ctx, userID, w.scope)
	if err != nil {
		return iam.RequestGrantor{}, err
	}
	return iam.RequestGrantor{Subject: subject, Grants: grants}, nil
}

// Request locks the physical request of this scope and returns the view the business layer works
// with. A request of another scope is not found here.
func (w *requestWriter) Request(ctx context.Context, id int64) (iam.MembershipRequest, error) {
	query := postgres.ORM(w.tx).MembershipRequest.Query().Where(membershiprequest.IDEQ(id), membershiprequest.TeamIDEQ(w.scope.ID))
	if _, err := query.ForUpdate().Only(ctx); err != nil {
		return iam.MembershipRequest{}, err
	}
	return readRequest(ctx, w.tx, id)
}

// Create stores one pending request. The transaction's database-clock millisecond reading stamps
// the request and its fourteen-day window, and a second pending request for the same account is
// reported as its own reason. No creator name is copied: the detail view reads the creator's
// current account name.
func (w *requestWriter) Create(ctx context.Context, kind string, userID int64, createdBy int64, roleID *int64) (iam.MembershipRequest, error) {
	id, err := postgres.NextID(ctx, w.tx)
	if err != nil {
		return iam.MembershipRequest{}, err
	}
	role := any(nil)
	if roleID != nil {
		role = *roleID
	}
	insert := entsql.Dialect(dialect.Postgres).Insert(membershiprequest.Table).
		Columns(
			membershiprequest.FieldID, membershiprequest.FieldKind, membershiprequest.FieldTeamID,
			membershiprequest.FieldUserID, membershiprequest.FieldCreatedBy,
			membershiprequest.FieldRoleID, membershiprequest.FieldStatus, membershiprequest.FieldCreatedAt,
			membershiprequest.FieldExpiresAt,
		)
	// Both boundaries come from the same stored millisecond so the window is exactly fourteen days.
	insert.Values(id, kind, w.scope.ID, userID, createdBy, role, "pending",
		w.now.UnixMilli(), w.now.Add(14*24*time.Hour).UnixMilli())
	if _, err := postgres.EntExec(ctx, w.tx, insert); err != nil {
		if postgres.UniqueViolation(err) {
			return iam.MembershipRequest{}, &biz.Error{Code: biz.CodeConflict, Reason: "pending_request_exists", Cause: err, Message: "A pending request already exists for this account"}
		}
		return iam.MembershipRequest{}, err
	}
	return readRequest(ctx, w.tx, id)
}

// Decide records the outcome. The decision time is this transaction's database-clock millisecond
// reading, and a nil role is cleared explicitly instead of being skipped.
func (w *requestWriter) Decide(ctx context.Context, request iam.MembershipRequest, status string, roleID *int64) (iam.MembershipRequest, error) {
	update := postgres.ORM(w.tx).MembershipRequest.UpdateOneID(request.ID).
		SetStatus(status).
		SetDecidedAt(w.now.UnixMilli()).
		AddVersion(1)
	if roleID != nil {
		update = update.SetRoleID(*roleID)
	} else {
		update = update.ClearRoleID()
	}
	if err := update.Exec(ctx); err != nil {
		return iam.MembershipRequest{}, err
	}
	return readRequest(ctx, w.tx, request.ID)
}

// ClosePendingForMember withdraws this account's still-pending requests of the same scope. Open
// joining is a real membership decision, so no stale application may remain for approval.
func (w *requestWriter) ClosePendingForMember(ctx context.Context, userID int64) error {
	_, err := postgres.ORM(w.tx).MembershipRequest.Update().
		Where(membershiprequest.TeamIDEQ(w.scope.ID), membershiprequest.UserIDEQ(userID), membershiprequest.StatusEQ("pending")).
		SetStatus("withdrawn").
		SetDecidedAt(w.now.UnixMilli()).
		Save(ctx)
	return err
}
