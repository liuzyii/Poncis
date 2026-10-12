package iam

import (
	"context"
	"errors"
	"testing"

	"poncis/backend/internal/biz"
)

type memberRemovalRepository struct {
	ManagementWriter
	scope        Scope
	targetRole   Role
	previousRole Role
	current      *Membership
	subject      MembershipSubject
	userErr      error
	stores       int
	notices      int
	stored       Membership
}

func (r *memberRemovalRepository) WithinScope(_ context.Context, _ Scope, run func(ManagementWriter) error) error {
	return run(r)
}
func (r *memberRemovalRepository) Role(_ context.Context, id int64) (Role, error) {
	if id == r.targetRole.ID {
		return r.targetRole, nil
	}
	return r.previousRole, nil
}

func TestMembershipActivationKeepsExistingRoleAndRevision(t *testing.T) {
	for _, active := range []bool{false, true} {
		repo := newMemberRemovalRepository("team")
		repo.current.RoleID = repo.targetRole.ID
		repo.current.Active = !active
		member, err := runMemberRemovalCommand(t, repo, 1, active, repo.current.Version)
		if err != nil || repo.stores != 1 || member.ID != repo.current.ID || member.Version != repo.current.Version+1 || member.Active != active || member.RoleID != repo.targetRole.ID {
			t.Fatal("membership activation changed its identity, role or revision", member, err)
		}
	}
}
func (r *memberRemovalRepository) Member(context.Context, int64) (*Membership, error) {
	return r.current, nil
}
func (r *memberRemovalRepository) User(context.Context, int64) (MembershipSubject, error) {
	return r.subject, r.userErr
}
func (r *memberRemovalRepository) StoreMember(_ context.Context, userID, roleID int64, active bool, current *Membership) (Membership, error) {
	r.stores++
	r.stored = Membership{ID: 40, UserID: userID, RoleID: roleID, Scope: r.scope, Active: active, Version: 1}
	if current != nil {
		r.stored.ID, r.stored.Version = current.ID, current.Version+1
	}
	return r.stored, nil
}
func (r *memberRemovalRepository) Notify(context.Context, int64, string) error {
	r.notices++
	return nil
}

func newMemberRemovalRepository(kind string) *memberRemovalRepository {
	scope := Scope{Kind: kind, ID: 10}
	return &memberRemovalRepository{
		scope:        scope,
		targetRole:   Role{ID: 20, Scope: scope, ManagementLevel: 200, Permissions: []string{ReadProject, EditTranslation}},
		previousRole: Role{ID: 21, Scope: scope, ManagementLevel: 200},
		current:      &Membership{ID: 40, UserID: 2, RoleID: 21, Scope: scope, Active: true, Version: 7},
		subject:      MembershipSubject{ID: 2},
	}
}

func runMemberRemovalCommand(t *testing.T, repo *memberRemovalRepository, actorID int64, active bool, expected int64) (Membership, error) {
	t.Helper()
	service, err := NewCommandService(repo)
	if err != nil {
		t.Fatal(err)
	}
	return service.PutMember(context.Background(), biz.Actor{ID: actorID}, repo.scope,
		Capabilities{ManagementLevel: 400, Permissions: DefaultPermissions(repo.scope.Kind)},
		MemberCommand{UserID: 2, RoleID: repo.targetRole.ID, Active: &active, ExpectedVersion: expected})
}

func TestMemberRemovalAllowsExistingIneligibleAccounts(t *testing.T) {
	states := []struct {
		name    string
		subject MembershipSubject
	}{
		{"disabled", MembershipSubject{ID: 2, Disabled: true}},
		{"placeholder", MembershipSubject{ID: 2, Disabled: true, IsPlaceholder: true}},
		{"needs-reset", MembershipSubject{ID: 2, NeedsReset: true}},
	}
	for _, kind := range []string{"team", "project"} {
		for _, state := range states {
			t.Run(kind+"/"+state.name, func(t *testing.T) {
				repo := newMemberRemovalRepository(kind)
				repo.subject = state.subject
				member, err := runMemberRemovalCommand(t, repo, 1, false, 7)
				if err != nil || repo.stores != 1 || member.ID != repo.current.ID || member.Active || member.Version != 8 || member.UserID != 2 {
					t.Fatal("ineligible account prevented removal of its existing relation", member, err, repo.stores)
				}
				wantNotices := 0
				if kind == "project" {
					wantNotices = 1
				}
				if repo.notices != wantNotices {
					t.Fatal("removal changed scope notification behavior", repo.notices)
				}
			})
			for _, operation := range []string{"restore", "join"} {
				t.Run(kind+"/"+state.name+"/"+operation, func(t *testing.T) {
					repo := newMemberRemovalRepository(kind)
					repo.subject = state.subject
					expected := int64(7)
					repo.current.Active = false
					if operation == "join" {
						repo.current, expected = nil, 0
					}
					_, err := runMemberRemovalCommand(t, repo, 1, true, expected)
					var failure *biz.Error
					if !errors.As(err, &failure) || repo.stores != 0 || repo.notices != 0 {
						t.Fatal("ineligible account was restored or joined", operation, err, repo.stores)
					}
				})
			}
		}
	}
}

func TestMemberRemovalRequiresExistingMembership(t *testing.T) {
	for _, kind := range []string{"team", "project"} {
		for _, account := range []string{"eligible", "unknown"} {
			t.Run(kind+"/"+account, func(t *testing.T) {
				repo := newMemberRemovalRepository(kind)
				repo.current = nil
				if account == "unknown" {
					repo.subject = MembershipSubject{}
					repo.userErr = &biz.Error{Code: biz.CodeNotFound, Message: "Account not found"}
				}
				_, err := runMemberRemovalCommand(t, repo, 1, false, 0)
				var failure *biz.Error
				if !errors.As(err, &failure) || repo.stores != 0 || repo.notices != 0 {
					t.Fatal("removing a nonmember created an inactive relation", account, err, repo.stores)
				}
			})
		}
	}
}

func TestMemberRemovalKeepsCreatorLevelSelfAndVersionProtections(t *testing.T) {
	for _, kind := range []string{"team", "project"} {
		for _, scenario := range []string{"current-creator", "current-level", "target-level", "self", "stale-version"} {
			t.Run(kind+"/"+scenario, func(t *testing.T) {
				repo := newMemberRemovalRepository(kind)
				actorID, expected := int64(1), int64(7)
				wantCode := biz.CodeConflict
				switch scenario {
				case "current-creator":
					code := "creator"
					repo.previousRole.TemplateCode = &code
					repo.previousRole.ManagementLevel = 500
				case "current-level":
					repo.previousRole.ManagementLevel = 400
					wantCode = biz.CodeForbidden
				case "target-level":
					repo.targetRole.ManagementLevel = 400
					wantCode = biz.CodeForbidden
				case "self":
					actorID = 2
				case "stale-version":
					expected = 6
				}
				_, err := runMemberRemovalCommand(t, repo, actorID, false, expected)
				var failure *biz.Error
				if !errors.As(err, &failure) || failure.Code != wantCode || repo.stores != 0 || repo.notices != 0 {
					t.Fatal("removal bypassed protected membership boundary", scenario, err, repo.stores)
				}
			})
		}
	}
}
