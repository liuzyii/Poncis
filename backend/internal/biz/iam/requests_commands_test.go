package iam

import (
	"context"
	"errors"
	"poncis/backend/internal/biz"
	"testing"
	"time"
)

func TestDecisionPolicySeparatesOutgoingInvitationsFromApplications(t *testing.T) {
	for _, test := range []struct {
		name, kind, decision      string
		actor, recipient, creator int64
		management                bool
		code                      biz.Code
	}{
		{"invitee accepts", "invitation", "accept", 2, 2, 1, false, ""},
		{"invitee declines", "invitation", "reject", 2, 2, 1, false, ""},
		{"inviter withdrawal needs management", "invitation", "withdraw", 1, 2, 1, true, ""},
		{"other manager withdraws", "invitation", "withdraw", 3, 2, 1, true, ""},
		{"invitee cannot withdraw as an individual", "invitation", "withdraw", 2, 2, 1, true, ""},
		{"creator equals invitee still needs management", "invitation", "withdraw", 2, 2, 2, true, ""},
		{"creator equals invitee can decline", "invitation", "reject", 2, 2, 2, false, ""},
		{"inviter cannot decline", "invitation", "reject", 1, 2, 1, false, biz.CodeForbidden},
		{"other manager cannot decline", "invitation", "reject", 3, 2, 1, false, biz.CodeForbidden},
		{"inviter cannot accept", "invitation", "accept", 1, 2, 1, false, biz.CodeForbidden},
		{"applicant withdraws", "application", "withdraw", 2, 2, 2, false, ""},
		{"applicant withdrawal does not depend on creator", "application", "withdraw", 2, 2, 1, false, ""},
		{"manager cannot withdraw application", "application", "withdraw", 3, 2, 2, false, biz.CodeForbidden},
		{"manager approves", "application", "accept", 3, 2, 2, true, ""},
		{"manager rejects", "application", "reject", 3, 2, 2, true, ""},
		{"applicant cannot approve", "application", "accept", 2, 2, 2, false, biz.CodeConflict},
		{"applicant cannot reject", "application", "reject", 2, 2, 2, false, biz.CodeConflict},
	} {
		t.Run(test.name, func(t *testing.T) {
			manage, err := DecisionNeedsManagement(biz.Actor{ID: test.actor, Admin: true}, MembershipRequest{Kind: test.kind, UserID: test.recipient, CreatedBy: test.creator}, test.decision)
			var failure *biz.Error
			if test.code == "" {
				if err != nil || manage != test.management {
					t.Fatal("decision authority changed", manage, err)
				}
			} else if !errors.As(err, &failure) || failure.Code != test.code {
				t.Fatal("invalid actor/decision combination was allowed", manage, err)
			}
		})
	}
}

type decisionCommandsFixture struct {
	RequestWriter
	request                              MembershipRequest
	reader                               Role
	readerError                          error
	readerReads, memberWrites, decisions int
	storedRole                           int64
	member                               *Membership
}

func (w *decisionCommandsFixture) WithinRequest(ctx context.Context, _ Scope, run func(RequestWriter) error) error {
	return run(w)
}
func (w *decisionCommandsFixture) Now() time.Time {
	return time.Date(2026, 10, 11, 0, 0, 0, 0, time.UTC)
}
func (w *decisionCommandsFixture) Request(context.Context, int64) (MembershipRequest, error) {
	return w.request, nil
}
func (w *decisionCommandsFixture) DefaultReaderRole(context.Context) (Role, error) {
	w.readerReads++
	return w.reader, w.readerError
}
func (w *decisionCommandsFixture) User(_ context.Context, id int64) (MembershipSubject, error) {
	return MembershipSubject{ID: id}, nil
}
func (w *decisionCommandsFixture) Member(context.Context, int64) (*Membership, error) {
	return w.member, nil
}
func (w *decisionCommandsFixture) StoreMember(_ context.Context, user, role int64, active bool, _ *Membership) (Membership, error) {
	w.memberWrites++
	w.storedRole = role
	return Membership{UserID: user, RoleID: role, Active: active}, nil
}
func (w *decisionCommandsFixture) Decide(_ context.Context, request MembershipRequest, status string, role *int64) (MembershipRequest, error) {
	w.decisions++
	request.Status = status
	request.RoleID = role
	return request, nil
}

func TestApplicationApprovalUsesReadersAndRefusesSuppliedRole(t *testing.T) {
	ctx := context.Background()
	scope := Scope{Kind: "team", ID: 10}
	code := "reader"
	reader := Role{ID: 11, Scope: scope, TemplateCode: &code, ManagementLevel: 100, Permissions: []string{ReadProject, ReadPage}}
	for _, test := range []struct {
		name         string
		role         *int64
		readerError  error
		activeMember bool
		version      int64
		wantCode     biz.Code
		wantReads    int
	}{
		{name: "default reader", version: 1, wantReads: 1},
		{name: "explicit reader rejected", role: &reader.ID, version: 1, wantCode: biz.CodeInvalid},
		{name: "missing preset fails without writes", readerError: errors.New("reader preset missing"), version: 1, wantReads: 1},
		{name: "existing active member protected", activeMember: true, version: 1, wantCode: biz.CodeConflict, wantReads: 1},
		{name: "stale request protected", version: 2, wantCode: biz.CodeConflict},
	} {
		t.Run(test.name, func(t *testing.T) {
			w := &decisionCommandsFixture{request: MembershipRequest{ID: 12, Kind: "application", Scope: scope, UserID: 2, CreatedBy: 2, Status: "pending", Version: 1, ExpiresAt: time.Date(2026, 10, 25, 0, 0, 0, 0, time.UTC)}, reader: reader, readerError: test.readerError}
			if test.activeMember {
				w.member = &Membership{UserID: 2, Active: true}
			}
			s, err := NewRequestCommandService(w)
			if err != nil {
				t.Fatal(err)
			}
			got, err := s.Decide(ctx, biz.Actor{ID: 1}, scope, Capabilities{Permissions: []string{ManageMembers, ReadProject, ReadPage}, ManagementLevel: 500}, RequestDecision{ID: 12, Decision: "accept", RoleID: test.role, ExpectedVersion: test.version})
			if test.readerError != nil {
				if !errors.Is(err, test.readerError) {
					t.Fatal("reader lookup error lost", err)
				}
			} else if test.wantCode != "" {
				var failure *biz.Error
				if !errors.As(err, &failure) || failure.Code != test.wantCode {
					t.Fatal("approval validation bypassed", got, err)
				}
			} else if err != nil || got.Status != "accepted" || got.RoleID == nil || *got.RoleID != reader.ID || w.storedRole != reader.ID || w.memberWrites != 1 || w.decisions != 1 {
				t.Fatal("application did not join with exactly the reader preset", got, err, w)
			}
			if w.readerReads != test.wantReads {
				t.Fatal("unexpected role reads", w.readerReads)
			}
			if err != nil && (w.memberWrites != 0 || w.decisions != 0) {
				t.Fatal("failed approval wrote membership or receipt", w)
			}
		})
	}
}

func TestOutgoingInvitationWithdrawalRequiresManagementForAnotherCreator(t *testing.T) {
	scope := Scope{Kind: "team", ID: 10}
	for _, permitted := range []bool{false, true} {
		w := &decisionCommandsFixture{request: MembershipRequest{ID: 12, Kind: "invitation", Scope: scope, UserID: 2, CreatedBy: 1, Status: "pending", Version: 1}}
		s, err := NewRequestCommandService(w)
		if err != nil {
			t.Fatal(err)
		}
		caps := Capabilities{}
		if permitted {
			caps.Permissions = []string{ManageMembers}
		}
		got, err := s.Decide(context.Background(), biz.Actor{ID: 3}, scope, caps, RequestDecision{ID: 12, Decision: "withdraw", ExpectedVersion: 1})
		var failure *biz.Error
		if permitted {
			if err != nil || got.Status != "withdrawn" || w.decisions != 1 {
				t.Fatal("manager could not withdraw outgoing invitation", got, err)
			}
		} else if !errors.As(err, &failure) || failure.Code != biz.CodeForbidden || w.decisions != 0 {
			t.Fatal("untrusted actor withdrew another inviter's request", err)
		}
		if w.memberWrites != 0 || w.readerReads != 0 {
			t.Fatal("withdrawal touched roles or membership", w)
		}
	}
}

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
		"preview": func() error { _, err := reads.JoinInfo(ctx, scope); return err },
		"list":    func() error { _, err := reads.ScopeRequests(ctx, scope, biz.Page{Limit: 10}); return err },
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
