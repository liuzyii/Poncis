package iam

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5/pgxpool"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/iam"
	"poncis/backend/internal/data/postgres"
	entmodel "poncis/backend/internal/data/postgres/ent"
	"poncis/backend/internal/data/postgres/ent/membershiprequestdetail"
	"poncis/backend/internal/data/postgres/ent/team"
	"poncis/backend/internal/data/postgres/ent/user"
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
		return 0, postgres.StorageError(err)
	}
	return id, nil
}

// Request reads the public detail of one team request.
func (r *RequestRepository) Request(ctx context.Context, id int64) (iam.MembershipRequest, error) {
	request, err := readRequest(ctx, r.db, id)
	if err != nil {
		return iam.MembershipRequest{}, postgres.StorageError(err)
	}
	return request, nil
}

// membershipRequestValue projects one request. Stored millisecond boundaries become business times
// at this boundary, and the optional decision time and role columns keep their absence. Display
// names come from the view, including the creator's current account name.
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
		CreatedAt:   postgres.Time(row.CreatedAt),
		ExpiresAt:   postgres.Time(row.ExpiresAt),
		DecidedAt:   postgres.TimePointer(row.DecidedAt),
		UserName:    row.UserName,
		CreatorName: row.CreatorName,
		ScopeName:   row.ScopeName,
		RoleName:    row.RoleName,
	}
}

// JoinInfo reads one coherent team preview without loading memberships or roles.
func (r *RequestRepository) JoinInfo(ctx context.Context, scope iam.Scope) (iam.JoinInfo, error) {
	row, err := postgres.ORM(r.db).Team.Query().Where(team.IDEQ(scope.ID)).
		Select(team.FieldName, team.FieldJoinPolicy).Only(ctx)
	if err != nil {
		return iam.JoinInfo{}, postgres.StorageError(err)
	}
	return iam.JoinInfo{ID: scope.ID, Kind: scope.Kind, Name: row.Name, Policy: row.JoinPolicy}, nil
}

// Settings reads the team's current join policy and version.
func (r *RequestRepository) Settings(ctx context.Context, scope iam.Scope) (iam.JoinSettings, error) {
	settings, err := requestSettings(ctx, r.db, scope)
	if err != nil {
		return iam.JoinSettings{}, postgres.StorageError(err)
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
		return nil, postgres.StorageError(err)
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
		return nil, postgres.StorageError(err)
	}
	values := make([]iam.MembershipRequest, 0, len(rows))
	for _, row := range rows {
		values = append(values, membershipRequestValue(row))
	}
	return values, nil
}
