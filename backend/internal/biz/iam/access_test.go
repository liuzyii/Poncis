package iam

import (
	"context"
	"errors"
	"poncis/backend/internal/biz"
	"slices"
	"testing"
)

type accessFixture struct {
	value   GrantSnapshot
	reads   int
	failure error
}

func TestCapabilityPublishesOneAuthorizedSnapshot(t *testing.T) {
	fixture := &accessFixture{value: GrantSnapshot{Team: Grant{Exists: true, Active: true, Permissions: []string{ReadProject, ReadPage}}}}
	service, err := NewAccessService(fixture)
	if err != nil {
		t.Fatal(err)
	}
	value, err := service.Capability(context.Background(), biz.Actor{ID: 719708611}, Scope{Kind: "project", ID: 703916114}, ReadProject)
	if err != nil || fixture.reads != 1 || !slices.Equal(value.Permissions, []string{ReadProject, ReadPage}) || value.ManagementLevel != 0 {
		t.Fatal("team reading did not publish its inherited permissions", err)
	}
	value, err = service.Capability(context.Background(), biz.Actor{Admin: true}, Scope{Kind: "team", ID: 2734521612}, ReadProject)
	if err != nil || fixture.reads != 1 || value.ManagementLevel != 1000 {
		t.Fatal("administrator reread roles", err)
	}
	first := teamPermissions[0]
	value.Permissions[0] = "injected"
	if teamPermissions[0] != first {
		t.Fatal("published mutable global permissions")
	}
	fixture.value.Team.Active = false
	var failure *biz.Error
	if _, err := service.Capability(context.Background(), biz.Actor{ID: 719708611}, Scope{Kind: "project", ID: 703916114}, ReadProject); !errors.As(err, &failure) || failure.Code != biz.CodeForbidden {
		t.Fatal("revoked scope accepted", err)
	}
}

func TestExplicitTeamMembershipAndFileCapabilityUseOneSnapshot(t *testing.T) {
	teamScope := Scope{Kind: "team", ID: 2734521612}
	projectScope := Scope{Kind: "project", ID: 703916114}
	fixture := &accessFixture{value: GrantSnapshot{Direct: Grant{Exists: true, Active: true}}}
	service, err := NewAccessService(fixture)
	if err != nil {
		t.Fatal(err)
	}
	actor := biz.Actor{ID: 719708611}
	if err := service.RequireTeamMember(context.Background(), actor, teamScope, ""); err != nil || fixture.reads != 1 {
		t.Fatal("team member incorrectly needs project translation permission", err)
	}
	fixture.value = GrantSnapshot{Team: Grant{Exists: true, Active: true, Permissions: []string{ReadPage}}}
	if err := service.RequireTeamMember(context.Background(), actor, projectScope, ReadPage); err != nil || fixture.reads != 2 {
		t.Fatal("file membership repeated snapshot or denied", err)
	}
	fixture.value.Team.Active = false
	var failure *biz.Error
	if err := service.RequireTeamMember(context.Background(), actor, projectScope, ""); !errors.As(err, &failure) || failure.Code != biz.CodeForbidden || fixture.reads != 3 {
		t.Fatal("revoked team accepted", err)
	}
	fixture.value = GrantSnapshot{Team: Grant{Exists: true, Active: true}, Direct: Grant{Exists: true, Active: false}}
	if err := service.RequireTeamMember(context.Background(), actor, projectScope, ""); !errors.As(err, &failure) || failure.Code != biz.CodeForbidden {
		t.Fatal("revoked project override retained a membership-only entry", err)
	}
	fixture.value = GrantSnapshot{Direct: Grant{Exists: true, Active: true, Permissions: []string{ReadPage}}}
	if err := service.RequireTeamMember(context.Background(), actor, projectScope, ReadPage); !errors.As(err, &failure) || failure.Code != biz.CodeForbidden {
		t.Fatal("project-only member acquired work glossary access", err)
	}
	before := fixture.reads
	if err := service.RequireTeamMember(context.Background(), biz.Actor{Admin: true}, teamScope, ""); err != nil || fixture.reads != before {
		t.Fatal("administrator performed unnecessary role lookup", err)
	}
}

func (r *accessFixture) Resolve(context.Context, Resource) (Scope, error) {
	return Scope{Kind: "project", ID: 703916114}, nil
}
func (r *accessFixture) Grants(context.Context, int64, Scope) (GrantSnapshot, error) {
	r.reads++
	return r.value, r.failure
}

func TestGrantRulesRequireActiveTeamAndRespectProjectOverrides(t *testing.T) {
	project := Scope{Kind: "project", ID: 703916114}
	team := Grant{Exists: true, Active: true, Permissions: DefaultPermissions("team"), Level: ProjectAdminLevel}
	cases := []struct {
		name     string
		snapshot GrantSnapshot
		write    bool
		read     bool
		level    int
	}{
		{"team administrator", GrantSnapshot{Team: team}, true, true, ProjectAdminLevel},
		{"explicit role", GrantSnapshot{Direct: Grant{Exists: true, Active: true, Permissions: []string{EditSource}, Level: 50}, Team: team}, true, false, 50},
		{"revoked explicit role blocks team administration and reading", GrantSnapshot{Direct: Grant{Exists: true, Active: false}, Team: team}, false, false, 0},
		{"empty explicit role blocks inheritance", GrantSnapshot{Direct: Grant{Exists: true, Active: true}, Team: team}, false, false, 0},
		{"team translator", GrantSnapshot{Team: Grant{Exists: true, Active: true, Permissions: []string{ReadPage, EditSource, EditTranslation, CreateProject}, Level: 200}}, true, true, 200},
		{"team read only", GrantSnapshot{Team: Grant{Exists: true, Active: true, Permissions: []string{ReadPage}}}, false, true, 0},
		{"revoked team", GrantSnapshot{Team: Grant{Exists: true, Active: false, Permissions: DefaultPermissions("team")}}, false, false, 0},
		{"revoked team blocks explicit role", GrantSnapshot{Team: Grant{Exists: true}, Direct: Grant{Exists: true, Active: true, Permissions: []string{EditSource, ReadPage}, Level: 200}}, false, false, 0},
		{"no team blocks explicit role", GrantSnapshot{Direct: Grant{Exists: true, Active: true, Permissions: []string{EditSource, ReadPage}, Level: 200}}, false, false, 0},
		{"no membership", GrantSnapshot{}, false, false, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, level := tc.snapshot.Permissions(project)
			if level != tc.level || tc.snapshot.Allows(project, EditSource) != tc.write || tc.snapshot.Allows(project, ReadPage) != tc.read || tc.snapshot.Allows(project, CreateProject) {
				t.Fatalf("project role inheritance changed: %+v", tc.snapshot)
			}
		})
	}
	teamScope := Scope{Kind: "team", ID: 2734521612}
	if (GrantSnapshot{Team: team}).Allows(teamScope, ReadProject) {
		t.Fatal("parent team grant leaked into a different direct scope")
	}
}

func TestAuthorizationReadsOnceAndObservesTheNextRequestRevocation(t *testing.T) {
	fixture := &accessFixture{value: GrantSnapshot{Direct: Grant{Exists: true, Active: true, Permissions: []string{EditSource}}, Team: Grant{Exists: true, Active: true}}}
	service, err := NewAccessService(fixture)
	if err != nil {
		t.Fatal(err)
	}
	scope := Scope{Kind: "project", ID: 703916114}
	actor := biz.Actor{ID: int64(1544389240)}
	if err := service.Authorize(context.Background(), actor, scope, EditSource); err != nil || fixture.reads != 1 {
		t.Fatalf("authorization was repeated or denied: %v reads=%d", err, fixture.reads)
	}
	fixture.value.Direct.Active = false
	err = service.Authorize(context.Background(), actor, scope, EditSource)
	var failure *biz.Error
	if !errors.As(err, &failure) || failure.Code != biz.CodeForbidden || fixture.reads != 2 {
		t.Fatalf("revocation was cached or misclassified: %v", err)
	}
	storageFailure := errors.New("grant database unavailable")
	fixture.failure = storageFailure
	if err := service.Authorize(context.Background(), actor, scope, EditSource); !errors.Is(err, storageFailure) {
		t.Fatal("storage error became permission denial")
	}
	fixture.failure = nil
	before := fixture.reads
	if err := service.Authorize(context.Background(), biz.Actor{ID: int64(3468633482), Admin: true}, scope, EditSource); err != nil || fixture.reads != before {
		t.Fatal("server-authenticated administrator repeated role reads")
	}
	for _, subject := range []biz.Actor{actor, {ID: int64(3468633482), Admin: true}} {
		if err := service.Authorize(context.Background(), subject, scope, ""); !errors.As(err, &failure) || failure.Code != biz.CodeForbidden {
			t.Fatal("missing route permission silently allowed access")
		}
	}
	if err := service.Authorize(context.Background(), actor, Scope{Kind: "other", ID: 703916114}, EditSource); !errors.As(err, &failure) || failure.Code != biz.CodeInvalid {
		t.Fatal("invalid scope became a permission decision")
	}
	if _, err := NewAccessService(nil); err == nil {
		t.Fatal("missing access dependency accepted")
	}
}

func TestAuthorizedAndGrantorCapabilitiesKeepTheirAuthoritativeSnapshotIndependent(t *testing.T) {
	scope := Scope{Kind: "team", ID: 10}
	grants := GrantSnapshot{Direct: Grant{Exists: true, Active: true, Level: 400, Permissions: []string{ReadPage, ManageMembers}}, Team: Grant{Exists: true, Active: true}}
	fixture := &accessFixture{value: grants}
	service, err := NewAccessService(fixture)
	if err != nil {
		t.Fatal(err)
	}
	capabilities, err := service.Capability(context.Background(), biz.Actor{ID: 20}, scope, ManageMembers)
	if err != nil || capabilities.ManagementLevel != 400 || !slices.Equal(capabilities.Permissions, grants.Direct.Permissions) || fixture.reads != 1 {
		t.Fatal("authorized snapshot changed", capabilities, err)
	}
	grantor := RequestGrantor{Subject: MembershipSubject{ID: 20}, Grants: grants}
	inviter, allowed := grantor.Capabilities(scope)
	if !allowed || inviter.ManagementLevel != 400 || !slices.Equal(inviter.Permissions, grants.Direct.Permissions) {
		t.Fatal("inviter snapshot differs from request admission", inviter)
	}
	for _, publishedScope := range []Scope{scope, {Kind: "project", ID: 30}} {
		permissions, _ := grants.Permissions(publishedScope)
		permissions[0] = EditSource
		if grants.Allows(publishedScope, EditSource) || !grants.Allows(publishedScope, ReadPage) {
			t.Fatal("published permissions rewrote their authoritative grant", publishedScope)
		}
	}
	capabilities.Permissions[0], inviter.Permissions[1] = EditSource, EditTranslation
	if !grants.Allows(scope, ReadPage) || !grants.Allows(scope, ManageMembers) || grants.Allows(scope, EditSource) || grants.Allows(scope, EditTranslation) {
		t.Fatal("published capabilities rewrote their authoritative grant")
	}
	grantor.Grants.Direct.Active = false
	if _, allowed := grantor.Capabilities(scope); allowed {
		t.Fatal("revoked inviter retained authority")
	}
}

func TestTeamAdministrationPublishesOnlyItsStoredStandardCapabilities(t *testing.T) {
	teamScope := Scope{Kind: "team", ID: 10}
	administrator := Grant{Exists: true, Active: true, Level: ProjectAdminLevel, Permissions: DefaultPermissions("team")}
	fixture := &accessFixture{value: GrantSnapshot{Direct: administrator}}
	service, err := NewAccessService(fixture)
	if err != nil {
		t.Fatal(err)
	}
	caps, err := service.Capability(context.Background(), biz.Actor{ID: 20}, teamScope, ManageMembers)
	if err != nil || fixture.reads != 1 || caps.ManagementLevel != administrator.Level || !slices.Equal(caps.Permissions, administrator.Permissions) {
		t.Fatal("team administrator snapshot changed", caps, err)
	}
	for _, permission := range DefaultPermissions("team") {
		if !slices.Contains(caps.Permissions, permission) {
			t.Fatal("team administrator omitted a stored project capability", permission)
		}
	}
	for _, template := range RoleTemplates("team") {
		if template.Code != "translator" {
			continue
		}
		role := Role{Permissions: template.Permissions, ManagementLevel: template.Level}
		if err := caps.ValidateGrant(role, true); err != nil {
			t.Fatal("team administrator cannot assign team translator", err)
		}
		if err := (RoleDraft{Name: "translator", Permissions: template.Permissions, ManagementLevel: template.Level}).Validate(teamScope, caps); err != nil {
			t.Fatal("team administrator cannot create team translator", err)
		}
	}
	minimal := Grant{Exists: true, Active: true, Permissions: []string{EditTranslation}, Level: 200}
	snapshot := GrantSnapshot{Direct: minimal}
	for _, permission := range []string{ReadProject, ManageProject, ManageMembers, CreateProject} {
		if snapshot.Allows(teamScope, permission) {
			t.Fatal("translation permission acquired team authority", permission)
		}
	}
	if !(GrantSnapshot{Team: minimal}).Allows(Scope{Kind: "project", ID: 30}, EditTranslation) || (GrantSnapshot{Team: minimal}).Allows(Scope{Kind: "project", ID: 30}, ManageMembers) {
		t.Fatal("project did not inherit the exact standard team capability")
	}
	reader := GrantSnapshot{Direct: Grant{Exists: true, Active: true, Permissions: []string{ReadProject, ReadPage}}}
	permissions, _ := reader.Permissions(teamScope)
	if !slices.Equal(permissions, []string{ReadProject, ReadPage}) || reader.Allows(teamScope, EditTranslation) {
		t.Fatal("team reading gained delegatable editing permissions")
	}
}

func TestScopeWithoutActiveTeamPublishesNoCapabilities(t *testing.T) {
	for _, test := range []struct {
		name, kind string
		grants     GrantSnapshot
	}{
		{"no team", "team", GrantSnapshot{}},
		{"no project team", "project", GrantSnapshot{}},
		{"orphan project override", "project", GrantSnapshot{Direct: Grant{Exists: true, Active: true, Permissions: DefaultPermissions("project"), Level: 500}}},
		{"revoked parent team", "project", GrantSnapshot{
			Direct: Grant{Exists: true, Active: true, Permissions: DefaultPermissions("project"), Level: 500},
			Team:   Grant{Exists: true, Active: false, Permissions: DefaultPermissions("team"), Level: 500},
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			scope := Scope{Kind: test.kind, ID: 10}
			fixture := &accessFixture{value: test.grants}
			service, err := NewAccessService(fixture)
			if err != nil {
				t.Fatal(err)
			}
			actor := biz.Actor{ID: 20}
			for _, permission := range DefaultPermissions(test.kind) {
				before := fixture.reads
				_, err := service.Capability(context.Background(), actor, scope, permission)
				var failure *biz.Error
				if !errors.As(err, &failure) || failure.Code != biz.CodeForbidden || fixture.reads != before+1 {
					t.Fatal("scope without an active team acquired capabilities or reread memberships", permission, err)
				}
				before = fixture.reads
				if err := service.Authorize(context.Background(), biz.Actor{ID: 30, Admin: true}, scope, permission); err != nil || fixture.reads != before {
					t.Fatal("platform administrator lost its exemption or reread memberships", permission, err)
				}
			}
			permissions, level, err := service.Permissions(context.Background(), actor, scope)
			if err != nil || permissions == nil || len(permissions) != 0 || level != 0 {
				t.Fatal("scope without an active team advertised capabilities", permissions, level, err)
			}
			before := fixture.reads
			var failure *biz.Error
			if err := service.RequireTeamMember(context.Background(), actor, scope, ""); !errors.As(err, &failure) || failure.Code != biz.CodeForbidden || fixture.reads != before+1 {
				t.Fatal("scope without an active team accepted a membership-only entry", err)
			}
		})
	}
}
