package iam

import (
	"context"
	"errors"
	"net/mail"
	"poncis/backend/internal/biz"
	"strconv"
	"strings"
	"time"
)

// JoinHost carries the minimum metadata of a team's join preview.
type JoinHost struct {
	Scope  Scope
	TeamID int64
	Name   string
}
type JoinSettings struct {
	ID      int64
	Scope   Scope
	Policy  string
	Version int64
}
type JoinInfo struct {
	ID     int64
	Kind   string
	Name   string
	Policy string
}
type MembershipRequest struct {
	ID          int64
	Kind        string
	Scope       Scope
	UserID      int64
	CreatedBy   int64
	RoleID      *int64
	Status      string
	Version     int64
	CreatedAt   time.Time
	ExpiresAt   time.Time
	DecidedBy   *int64
	DecidedAt   *time.Time
	UserName    string
	CreatorName string
	ScopeName   string
	RoleName    *string
}
type RequestReader interface {
	AccountIDByEmail(context.Context, string) (int64, error)
	Host(context.Context, Scope) (JoinHost, error)
	Settings(context.Context, Scope) (JoinSettings, error)
	Inbox(context.Context, int64, biz.Page) ([]MembershipRequest, error)
	ScopeRequests(context.Context, Scope, biz.Page) ([]MembershipRequest, error)
	Request(context.Context, int64) (MembershipRequest, error)
}

// ValidateJoinScope keeps membership requests at the team boundary. Project access comes from
// team roles and optional project overrides, never a second joining process.
func ValidateJoinScope(scope Scope) error {
	if scope.Kind != "team" || scope.ID <= 0 {
		return &biz.Error{Code: biz.CodeInvalid, Message: "A valid team scope is required"}
	}
	return nil
}

// Request publishes the metadata of one request; whether it exists is the reader's answer.
func (s *RequestService) Request(ctx context.Context, id int64) (MembershipRequest, error) {
	request, err := s.reader.Request(ctx, id)
	if err != nil {
		return MembershipRequest{}, err
	}
	if err := ValidateJoinScope(request.Scope); err != nil {
		return MembershipRequest{}, err
	}
	return request, nil
}

type RequestService struct{ reader RequestReader }

func NewRequestService(reader RequestReader) (*RequestService, error) {
	if reader == nil {
		return nil, errors.New("membership request service requires a reader")
	}
	return &RequestService{reader: reader}, nil
}

// ResolveInvitee accepts a decimal account ID or a bare email address. Account eligibility and
// membership are still checked by Invite in its transaction, after the entry authorized the scope.
func (s *RequestService) ResolveInvitee(ctx context.Context, account string) (int64, error) {
	account = strings.TrimSpace(account)
	if id, err := strconv.ParseInt(account, 10, 64); err == nil && id > 0 && strconv.FormatInt(id, 10) == account {
		return id, nil
	}
	account = strings.ToLower(account)
	address, err := mail.ParseAddress(account)
	if err != nil || len(account) > 254 || address.Address != account {
		return 0, &biz.Error{Code: biz.CodeInvalid, Message: "Account ID or a valid email required"}
	}
	return s.reader.AccountIDByEmail(ctx, account)
}

// Host resolves the minimum metadata of one join target. A missing host is not found; no role is
// read here, because the caller was already authorized at the entry.
func (s *RequestService) Host(ctx context.Context, scope Scope) (JoinHost, error) {
	if err := ValidateJoinScope(scope); err != nil {
		return JoinHost{}, err
	}
	return s.reader.Host(ctx, scope)
}

// Settings publishes the join policy of one scope. A scope without a stored row is the documented
// first-write state: closed at version zero.
func (s *RequestService) Settings(ctx context.Context, scope Scope) (JoinSettings, error) {
	if err := ValidateJoinScope(scope); err != nil {
		return JoinSettings{}, err
	}
	return s.reader.Settings(ctx, scope)
}

// Info publishes the already approved host with its policy. The host was resolved by the entry, so
// neither the host row nor any role is read twice.
func (s *RequestService) Info(ctx context.Context, host JoinHost) (JoinInfo, error) {
	if err := ValidateJoinScope(host.Scope); err != nil {
		return JoinInfo{}, err
	}
	settings, err := s.reader.Settings(ctx, host.Scope)
	if err != nil {
		return JoinInfo{}, err
	}
	return JoinInfo{ID: host.Scope.ID, Kind: host.Scope.Kind, Name: host.Name, Policy: settings.Policy}, nil
}

// Inbox pages invitations received by the caller and their own applications. An administrator's
// outgoing team invitations are not part of their personal inbox.
func (s *RequestService) Inbox(ctx context.Context, actor biz.Actor, page biz.Page) (biz.PageResult[MembershipRequest], error) {
	if actor.ID <= 0 {
		return biz.PageResult[MembershipRequest]{}, &biz.Error{Code: biz.CodeUnauthorized, Message: "A signed-in account is required"}
	}
	if err := page.Validate(); err != nil {
		return biz.PageResult[MembershipRequest]{}, err
	}
	requests, err := s.reader.Inbox(ctx, actor.ID, biz.Page{After: page.After, Limit: page.Limit + 1})
	if err != nil {
		return biz.PageResult[MembershipRequest]{}, err
	}
	return biz.FinishPage(requests, page, func(request MembershipRequest) int64 { return request.ID }), nil
}

// ScopeRequests pages every request of one scope, in every state. The entry already decided the
// member management capability once, so no role is read here.
func (s *RequestService) ScopeRequests(ctx context.Context, scope Scope, page biz.Page) (biz.PageResult[MembershipRequest], error) {
	if err := ValidateJoinScope(scope); err != nil {
		return biz.PageResult[MembershipRequest]{}, err
	}
	if err := page.Validate(); err != nil {
		return biz.PageResult[MembershipRequest]{}, err
	}
	requests, err := s.reader.ScopeRequests(ctx, scope, biz.Page{After: page.After, Limit: page.Limit + 1})
	if err != nil {
		return biz.PageResult[MembershipRequest]{}, err
	}
	return biz.FinishPage(requests, page, func(request MembershipRequest) int64 { return request.ID }), nil
}
