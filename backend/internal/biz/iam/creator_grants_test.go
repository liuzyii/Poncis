package iam

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"poncis/backend/internal/biz"
)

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
func (w *creatorGrantRequestWriter) Subject(_ context.Context, userID int64) (MembershipSubject, error) {
	return MembershipSubject{ID: userID}, nil
}
func (w *creatorGrantRequestWriter) Member(context.Context, int64) (*Membership, error) {
	w.repo.memberReads++
	return nil, nil
}
func (w *creatorGrantRequestWriter) Create(_ context.Context, kind string, userID, actorID int64, roleID *int64) (MembershipRequest, error) {
	w.repo.creates++
	return MembershipRequest{ID: 40, Kind: kind, UserID: userID, CreatedBy: actorID, RoleID: roleID}, nil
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
