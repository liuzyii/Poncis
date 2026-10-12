package iam

import (
	"context"
	"errors"
	"testing"

	"poncis/backend/internal/biz"
)

type teamOnlyRequestRepository struct {
	RequestReader
	reads, writes int
}

func (r *teamOnlyRequestRepository) Request(context.Context, int64) (MembershipRequest, error) {
	r.reads++
	return MembershipRequest{Scope: Scope{Kind: "project", ID: 10}}, nil
}

func (r *teamOnlyRequestRepository) WithinRequest(context.Context, Scope, func(RequestWriter) error) error {
	r.writes++
	return nil
}

func TestMembershipRequestsOnlyAcceptTeamScopes(t *testing.T) {
	ctx := context.Background()
	repo := &teamOnlyRequestRepository{}
	reads, err := NewRequestService(repo)
	if err != nil {
		t.Fatal(err)
	}
	writes, err := NewRequestCommandService(repo)
	if err != nil {
		t.Fatal(err)
	}
	scope := Scope{Kind: "project", ID: 10}
	actor := biz.Actor{ID: 1, Admin: true}
	for name, run := range map[string]func() error{
		"host":           func() error { _, err := reads.Host(ctx, scope); return err },
		"settings read":  func() error { _, err := reads.Settings(ctx, scope); return err },
		"preview":        func() error { _, err := reads.Info(ctx, JoinHost{Scope: scope}); return err },
		"list":           func() error { _, err := reads.ScopeRequests(ctx, scope, biz.Page{Limit: 10}); return err },
		"settings write": func() error { _, err := writes.Settings(ctx, scope, SettingsCommand{Policy: "approval"}); return err },
		"invitation": func() error {
			_, err := writes.Invite(ctx, actor, scope, administratorCapabilities(scope), InvitationCommand{UserID: 2, RoleID: 20})
			return err
		},
		"application": func() error { _, err := writes.Apply(ctx, actor, scope); return err },
		"decision": func() error {
			_, err := writes.Decide(ctx, actor, scope, administratorCapabilities(scope), RequestDecision{ID: 30, Decision: "accept", ExpectedVersion: 1})
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			var failure *biz.Error
			if err := run(); !errors.As(err, &failure) || failure.Code != biz.CodeInvalid || repo.reads != 0 || repo.writes != 0 {
				t.Fatal("project request reached storage", err, repo)
			}
		})
	}
	var failure *biz.Error
	if _, err := reads.Request(ctx, 30); !errors.As(err, &failure) || failure.Code != biz.CodeInvalid || repo.reads != 1 || repo.writes != 0 {
		t.Fatal("request entry accepted a project request record", err, repo)
	}
	if err := ValidateJoinScope(Scope{Kind: "team", ID: 10}); err != nil {
		t.Fatal("valid team scope rejected", err)
	}
	if err := ValidateJoinScope(Scope{Kind: "team"}); !errors.As(err, &failure) || failure.Code != biz.CodeInvalid {
		t.Fatal("empty team ID accepted", err)
	}
}
