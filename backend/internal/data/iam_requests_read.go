package data

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5/pgxpool"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/iam"
	entmodel "poncis/backend/internal/data/ent"
	"poncis/backend/internal/data/ent/membershiprequestdetail"
	"poncis/backend/internal/data/ent/user"
	"poncis/backend/internal/data/postgres"
)

type RequestRepository struct{ db *pgxpool.Pool }

var _ iam.RequestReader = (*RequestRepository)(nil)

func NewRequestRepository(db *pgxpool.Pool) (*RequestRepository, error) {
	if db == nil {
		return nil, errors.New("membership request repository requires a database pool")
	}
	return &RequestRepository{db: db}, nil
}

// AccountIDByEmail resolves a normalized address without reading credentials or member roles.
func (r *RequestRepository) AccountIDByEmail(ctx context.Context, email string) (int64, error) {
	id, err := postgres.ORM(r.db).User.Query().Where(user.EmailEQ(email)).OnlyID(ctx)
	if err != nil {
		return 0, storageError(err)
	}
	return id, nil
}

// Request reads the public detail of one team request.
func (r *RequestRepository) Request(ctx context.Context, id int64) (iam.MembershipRequest, error) {
	request, err := readRequest(ctx, r.db, id)
	if err != nil {
		return iam.MembershipRequest{}, storageError(err)
	}
	return request, nil
}

// joinSettingsValue projects the stored team policy.
func joinSettingsValue(row *entmodel.JoinSetting) iam.JoinSettings {
	scope := iam.Scope{Kind: "team", ID: row.TeamID}
	return iam.JoinSettings{ID: row.ID, Scope: scope, Policy: row.Policy, Version: row.Version}
}

// membershipRequestValue projects one request. The optional decision and role columns keep their
// absence, and the display names come from the view.
func membershipRequestValue(row *entmodel.MembershipRequestDetail) iam.MembershipRequest {
	scope := iam.Scope{Kind: "team", ID: row.TeamID}
	return iam.MembershipRequest{
		ID:          row.ID,
		Kind:        row.Kind,
		Scope:       scope,
		UserID:      row.UserID,
		CreatedBy:   row.CreatedBy,
		RoleID:      row.RoleID,
		Status:      row.Status,
		Version:     row.Version,
		CreatedAt:   row.CreatedAt,
		ExpiresAt:   row.ExpiresAt,
		DecidedBy:   row.DecidedBy,
		DecidedAt:   row.DecidedAt,
		UserName:    row.UserName,
		CreatorName: row.CreatorName,
		ScopeName:   row.ScopeName,
		RoleName:    row.RoleName,
	}
}

// Host reads the smallest projection of one join target, sharing the request transaction's query.
func (r *RequestRepository) Host(ctx context.Context, scope iam.Scope) (iam.JoinHost, error) {
	host, err := requestHost(ctx, r.db, scope)
	if err != nil {
		return iam.JoinHost{}, storageError(err)
	}
	return host, nil
}

// Settings reads the stored join policy, sharing the request transaction's query. A scope without a
// row has the documented first-write state: closed at version zero, without an invented identifier.
func (r *RequestRepository) Settings(ctx context.Context, scope iam.Scope) (iam.JoinSettings, error) {
	settings, err := requestSettings(ctx, r.db, scope)
	if err != nil {
		return iam.JoinSettings{}, storageError(err)
	}
	return settings, nil
}

// Inbox lists requests whose subject is the caller: received invitations and their applications.
// Outgoing team invitations belong exclusively in that team's management list.
func (r *RequestRepository) Inbox(ctx context.Context, actorID int64, page biz.Page) ([]iam.MembershipRequest, error) {
	query := postgres.ORM(r.db).MembershipRequestDetail.Query().
		Where(membershiprequestdetail.UserIDEQ(actorID)).
		Order(membershiprequestdetail.ByID()).
		Limit(page.Limit)
	if page.After != 0 {
		query = query.Where(membershiprequestdetail.IDGT(page.After))
	}
	rows, err := query.All(ctx)
	if err != nil {
		return nil, storageError(err)
	}
	values := make([]iam.MembershipRequest, 0, len(rows))
	for _, row := range rows {
		values = append(values, membershipRequestValue(row))
	}
	return values, nil
}

// ScopeRequests lists every request of one real scope in any state, using the same order and cursor
// as the inbox.
func (r *RequestRepository) ScopeRequests(ctx context.Context, scope iam.Scope, page biz.Page) ([]iam.MembershipRequest, error) {
	if err := iam.ValidateJoinScope(scope); err != nil {
		return nil, err
	}
	query := postgres.ORM(r.db).MembershipRequestDetail.Query().
		Where(membershiprequestdetail.TeamIDEQ(scope.ID)).
		Order(membershiprequestdetail.ByID()).
		Limit(page.Limit)
	if page.After != 0 {
		query = query.Where(membershiprequestdetail.IDGT(page.After))
	}
	rows, err := query.All(ctx)
	if err != nil {
		return nil, storageError(err)
	}
	values := make([]iam.MembershipRequest, 0, len(rows))
	for _, row := range rows {
		values = append(values, membershipRequestValue(row))
	}
	return values, nil
}
