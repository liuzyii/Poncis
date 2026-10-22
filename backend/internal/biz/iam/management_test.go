package iam

import (
	"context"
	"errors"
	"fmt"
	"poncis/backend/internal/biz"
	"testing"
	"time"
)

type contributorReader struct {
	ManagementReader
	projectID int64
	reads     int
	rows      []Contributor
	err       error
}

func (r *contributorReader) Contributors(_ context.Context, projectID int64) ([]Contributor, error) {
	r.projectID, r.reads = projectID, r.reads+1
	return r.rows, r.err
}

func TestContributorsValidateProjectAndKeepHistoricalAccounts(t *testing.T) {
	ctx := context.Background()
	repo := &contributorReader{}
	service, err := NewManagementService(repo)
	if err != nil {
		t.Fatal(err)
	}
	for _, scope := range []Scope{{Kind: "project"}, {Kind: "team", ID: 10}, {Kind: "other", ID: 10}} {
		var failure *biz.Error
		if _, err := service.Contributors(ctx, scope); !errors.As(err, &failure) || failure.Code != biz.CodeInvalid || repo.reads != 0 {
			t.Fatal("non-project contributor query reached storage", scope, err)
		}
	}
	scope := Scope{Kind: "project", ID: 100}
	values, err := service.Contributors(ctx, scope)
	if err != nil || values == nil || len(values) != 0 || repo.projectID != scope.ID {
		t.Fatal("empty ledger or exact project changed", values, err)
	}
	stamp := time.Date(2026, 10, 11, 0, 0, 0, 0, time.UTC)
	repo.rows = []Contributor{{UserID: 200, Name: "historical editor", Disabled: true, IsPlaceholder: true,
		LastEditedAt: stamp, Membership: &Membership{ID: 300, UserID: 200, Scope: scope, Active: false, Version: 2}}}
	values, err = service.Contributors(ctx, scope)
	if err != nil || len(values) != 1 || !values[0].Disabled || !values[0].IsPlaceholder || values[0].Membership.Active || values[0].LastEditedAt != stamp {
		t.Fatal("historical contributor was filtered or acquired access", values, err)
	}
	repo.err = errors.New("storage unavailable")
	if _, err := service.Contributors(ctx, scope); !errors.Is(err, repo.err) {
		t.Fatal("storage error hidden", err)
	}
}

func creatorGrantRole(scope Scope) Role {
	code := "creator"
	return Role{ID: 30, Scope: scope, TemplateCode: &code, Name: "创建者", ManagementLevel: 500, Permissions: DefaultPermissions(scope.Kind)}
}

func requireCreatorGrantConflict(t *testing.T, err error) {
	t.Helper()
	var failure *biz.Error
	if !errors.As(err, &failure) || failure.Code != biz.CodeConflict {
		t.Fatal("creator grant must be rejected even with administrator capabilities", err)
	}
}

type creatorGrantCommands struct {
	scope       Scope
	role        Role
	roleReads   int
	memberReads int
	stores      int
	creates     int
}

func (r *creatorGrantCommands) WithinScope(ctx context.Context, _ Scope, run func(ManagementWriter) error) error {
	return run(&creatorGrantManagementWriter{repo: r})
}

func (r *creatorGrantCommands) WithinRequest(ctx context.Context, _ Scope, run func(RequestWriter) error) error {
	return run(&creatorGrantRequestWriter{repo: r})
}

type creatorGrantManagementWriter struct {
	ManagementWriter
	repo *creatorGrantCommands
}

func (w *creatorGrantManagementWriter) Role(context.Context, int64) (Role, error) {
	w.repo.roleReads++
	return w.repo.role, nil
}
func (w *creatorGrantManagementWriter) Member(context.Context, int64) (*Membership, error) {
	w.repo.memberReads++
	return nil, nil
}
func (w *creatorGrantManagementWriter) User(_ context.Context, userID int64) (MembershipSubject, error) {
	return MembershipSubject{ID: userID}, nil
}
func (w *creatorGrantManagementWriter) StoreMember(_ context.Context, userID, roleID int64, active bool, _ *Membership) (Membership, error) {
	w.repo.stores++
	return Membership{ID: 40, UserID: userID, RoleID: roleID, Scope: w.repo.scope, Active: active}, nil
}
func (w *creatorGrantManagementWriter) Notify(context.Context, int64, string) error { return nil }

type creatorGrantRequestWriter struct {
	RequestWriter
	repo *creatorGrantCommands
}

func (w *creatorGrantRequestWriter) Role(context.Context, int64) (Role, error) {
	w.repo.roleReads++
	return w.repo.role, nil
}
func (w *creatorGrantRequestWriter) User(_ context.Context, userID int64) (MembershipSubject, error) {
	return MembershipSubject{ID: userID}, nil
}
func (w *creatorGrantRequestWriter) Member(context.Context, int64) (*Membership, error) {
	w.repo.memberReads++
	return nil, nil
}
func (w *creatorGrantRequestWriter) Create(_ context.Context, value MembershipRequest) (MembershipRequest, error) {
	w.repo.creates++
	value.ID = 40
	return value, nil
}

func TestCreatorRoleInvitationAndMemberCommandsNeverWrite(t *testing.T) {
	ctx := context.Background()
	actor := biz.Actor{ID: 1, Admin: true}
	for _, kind := range []string{"team", "project"} {
		scope := Scope{Kind: kind, ID: 10}
		capabilities := administratorCapabilities(scope)
		if kind == "team" {
			t.Run(kind+"/invite", func(t *testing.T) {
				repo := &creatorGrantCommands{scope: scope, role: creatorGrantRole(scope)}
				service, err := NewRequestCommandService(repo)
				if err != nil {
					t.Fatal(err)
				}
				_, err = service.Invite(ctx, actor, scope, capabilities, InvitationCommand{UserID: 2, RoleID: repo.role.ID})
				requireCreatorGrantConflict(t, err)
				if repo.roleReads != 1 || repo.memberReads != 0 || repo.creates != 0 || repo.stores != 0 {
					t.Fatal("creator invitation reached recipient processing or writes", repo)
				}
			})
		}
		for _, active := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/put-member/active=%t", kind, active), func(t *testing.T) {
				repo := &creatorGrantCommands{scope: scope, role: creatorGrantRole(scope)}
				service, err := NewCommandService(repo)
				if err != nil {
					t.Fatal(err)
				}
				_, err = service.PutMember(ctx, actor, scope, capabilities, MemberCommand{UserID: 2, RoleID: repo.role.ID, Active: &active})
				requireCreatorGrantConflict(t, err)
				if repo.roleReads != 1 || repo.memberReads != 0 || repo.stores != 0 || repo.creates != 0 {
					t.Fatal("creator membership change reached recipient processing or writes", repo)
				}
			})
		}
	}
}

type creatorGrantInitializer struct {
	scope         Scope
	templates     int
	creatorRoleID int64
	assignedUser  int64
	assignedRole  int64
	assignments   int
}

func (w *creatorGrantInitializer) Scope() Scope { return w.scope }
func (w *creatorGrantInitializer) CreateTemplate(_ context.Context, template RoleTemplate) (int64, error) {
	w.templates++
	roleID := int64(100 + w.templates)
	if template.Code == "creator" {
		w.creatorRoleID = roleID
	}
	return roleID, nil
}
func (w *creatorGrantInitializer) AssignCreator(_ context.Context, userID, roleID int64) error {
	w.assignments++
	w.assignedUser, w.assignedRole = userID, roleID
	return nil
}

func TestCreatorRoleInitializationStillAssignsCreator(t *testing.T) {
	for _, kind := range []string{"team", "project"} {
		t.Run(kind, func(t *testing.T) {
			initializer := &creatorGrantInitializer{scope: Scope{Kind: kind, ID: 10}}
			templates := RoleTemplates(kind)
			if err := InitializeScope(context.Background(), initializer, 20, templates); err != nil {
				t.Fatal("automatic creator assignment was rejected", err)
			}
			if initializer.templates != len(templates) || initializer.creatorRoleID == 0 || initializer.assignments != 1 || initializer.assignedUser != 20 || initializer.assignedRole != initializer.creatorRoleID {
				t.Fatal("initialization did not assign the generated creator role to its creator", initializer)
			}
		})
	}
}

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
