package data

import (
	"context"
	"errors"
	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/iam"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Commands use real scoped transactions with one pooled connection, never the development DB.
func verifyManagementCommands(t *testing.T, ctx context.Context, pool *pgxpool.Pool, first int64, second int64) {
	t.Helper()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	expect := func(err error, code biz.Code) {
		t.Helper()
		var failure *biz.Error
		if !errors.As(err, &failure) || failure.Code != code {
			t.Fatalf("wanted %s, got %v", code, err)
		}
	}
	teamRepo, err := NewTeamRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	teams, err := iam.NewTeamService(teamRepo)
	if err != nil {
		t.Fatal(err)
	}
	creator := biz.Actor{ID: first, Name: "creator"}
	one, err := teams.Create(ctx, creator, iam.TeamDraft{Name: "management commands"})
	if err != nil {
		t.Fatal(err)
	}
	two, err := teams.Create(ctx, creator, iam.TeamDraft{Name: "other commands team"})
	if err != nil {
		t.Fatal(err)
	}
	repo, err := NewManagementRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	commands, err := iam.NewCommandService(repo)
	if err != nil {
		t.Fatal(err)
	}
	scope := iam.Scope{Kind: "team", ID: one.ID}
	caps := iam.Capabilities{Permissions: iam.DefaultPermissions("team"), ManagementLevel: 500}
	reader, err := commands.CreateRole(ctx, scope, caps, iam.RoleDraft{Name: "custom reader", Permissions: []string{iam.ReadProject, iam.ReadProject}, ManagementLevel: 150})
	if err != nil || reader.Version != 1 || len(reader.Permissions) != 1 {
		t.Fatal("role defaults/normalization", err)
	}
	_, err = commands.CreateRole(ctx, scope, caps, iam.RoleDraft{Name: "team translator", Permissions: []string{iam.EditTranslation}, ManagementLevel: 150})
	if err != nil {
		t.Fatal("team role cannot carry project translation permissions", err)
	}
	_, err = commands.CreateRole(ctx, scope, caps, iam.RoleDraft{Name: "unknown permission", Permissions: []string{"other.permission"}, ManagementLevel: 150})
	expect(err, biz.CodeForbidden)
	var creatorRole int64
	if err := pool.QueryRow(ctx, `SELECT id FROM roles WHERE team_id=$1 AND template_code='creator'`, one.ID).Scan(&creatorRole); err != nil {
		t.Fatal(err)
	}
	_, err = commands.EditRole(ctx, creator, scope, caps, iam.RoleEditCommand{ID: creatorRole, ExpectedVersion: 1, Remove: true})
	expect(err, biz.CodeConflict)
	name := "changed custom reader"
	changed, err := commands.EditRole(ctx, creator, scope, caps, iam.RoleEditCommand{ID: reader.ID, ExpectedVersion: 1, Name: &name})
	if err != nil || changed.Version != 2 || changed.Name != name {
		t.Fatal("role partial update", err)
	}
	_, err = commands.EditRole(ctx, creator, scope, caps, iam.RoleEditCommand{ID: reader.ID, ExpectedVersion: 1, Name: &name})
	expect(err, biz.CodeConflict)
	member, err := commands.PutMember(ctx, creator, scope, caps, iam.MemberCommand{UserID: second, RoleID: reader.ID, ExpectedVersion: 0})
	if err != nil || !member.Active || member.Version != 1 {
		t.Fatal("new member/version", err)
	}
	_, err = commands.PutMember(ctx, creator, scope, caps, iam.MemberCommand{UserID: second, RoleID: reader.ID, ExpectedVersion: 0})
	expect(err, biz.CodeConflict)
	_, err = commands.PutMember(ctx, biz.Actor{ID: second}, scope, caps, iam.MemberCommand{UserID: second, RoleID: reader.ID, ExpectedVersion: 1})
	expect(err, biz.CodeConflict)
	_, err = commands.PutMember(ctx, creator, scope, caps, iam.MemberCommand{UserID: second, RoleID: creatorRole, ExpectedVersion: 1})
	expect(err, biz.CodeConflict)
	_, err = commands.PutMember(ctx, biz.Actor{ID: second}, scope, caps, iam.MemberCommand{UserID: first, RoleID: reader.ID, ExpectedVersion: 1})
	expect(err, biz.CodeConflict)
	off := false
	member, err = commands.PutMember(ctx, creator, scope, caps, iam.MemberCommand{UserID: second, RoleID: reader.ID, Active: &off, ExpectedVersion: 1})
	if err != nil || member.Active || member.Version != 2 {
		t.Fatal("deactivate member", err)
	}
	_, err = commands.EditRole(ctx, creator, scope, caps, iam.RoleEditCommand{ID: reader.ID, ExpectedVersion: 2, Remove: true})
	expect(err, biz.CodeConflict)
	expect(commands.Leave(ctx, biz.Actor{ID: second}, scope, 2), biz.CodeNotFound)
	member, err = commands.PutMember(ctx, creator, scope, caps, iam.MemberCommand{UserID: second, RoleID: reader.ID, ExpectedVersion: 2})
	if err != nil {
		t.Fatal(err)
	}
	expect(commands.Leave(ctx, creator, scope, 1), biz.CodeConflict)
	unused, err := commands.CreateRole(ctx, scope, caps, iam.RoleDraft{Name: "unused", ManagementLevel: 10})
	if err != nil {
		t.Fatal(err)
	}
	deleted, err := commands.EditRole(ctx, creator, scope, caps, iam.RoleEditCommand{ID: unused.ID, ExpectedVersion: 1, Remove: true})
	if err != nil || deleted.ID != unused.ID {
		t.Fatal("delete should report removed role", err)
	}
	var count int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM roles WHERE id=$1`, unused.ID).Scan(&count); err != nil || count != 0 {
		t.Fatal("role not deleted", err)
	}
	invited := fixtureID()
	exec(`INSERT INTO users(id,name,email,password_hash) VALUES($1,'invite subject','management-invite@example.invalid','synthetic')`, invited)
	pending, err := commands.CreateRole(ctx, scope, caps, iam.RoleDraft{Name: "pending invitation", ManagementLevel: 10})
	if err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO membership_requests(id,kind,team_id,user_id,created_by,role_id,expires_at) VALUES($1,'invitation',$2,$3,$4,$5,now()+interval '1 day')`, fixtureID(), one.ID, invited, first, pending.ID)
	_, err = commands.EditRole(ctx, creator, scope, caps, iam.RoleEditCommand{ID: pending.ID, ExpectedVersion: 1, Remove: true})
	expect(err, biz.CodeConflict)
	exec(`UPDATE users SET disabled=true WHERE id=$1`, invited)
	_, err = commands.PutMember(ctx, creator, scope, caps, iam.MemberCommand{UserID: invited, RoleID: reader.ID, ExpectedVersion: 0})
	expect(err, biz.CodeInvalid)
	_, err = commands.PutMember(ctx, creator, scope, caps, iam.MemberCommand{UserID: invited, RoleID: reader.ID, Active: &off, ExpectedVersion: 0})
	expect(err, biz.CodeNotFound)
	exec(`INSERT INTO memberships(id,user_id,team_id,role_id,active) VALUES($1,$2,$3,$4,true)`, fixtureID(), invited, one.ID, reader.ID)
	removed, err := commands.PutMember(ctx, creator, scope, caps, iam.MemberCommand{UserID: invited, RoleID: reader.ID, Active: &off, ExpectedVersion: 1})
	if err != nil || removed.Active || removed.Version != 2 {
		t.Fatal("disabled account cannot be removed from its team", err, removed)
	}
	_, err = commands.PutMember(ctx, creator, scope, caps, iam.MemberCommand{UserID: invited, RoleID: reader.ID, ExpectedVersion: removed.Version})
	expect(err, biz.CodeInvalid)
	exec(`UPDATE users SET disabled=false,needs_reset=true WHERE id=$1`, invited)
	_, err = commands.PutMember(ctx, creator, scope, caps, iam.MemberCommand{UserID: invited, RoleID: reader.ID, ExpectedVersion: removed.Version})
	expect(err, biz.CodeInvalid)
	foreignRole, err := commands.CreateRole(ctx, iam.Scope{Kind: "team", ID: two.ID}, caps, iam.RoleDraft{Name: "foreign", ManagementLevel: 10})
	if err != nil {
		t.Fatal(err)
	}
	_, err = commands.PutMember(ctx, creator, scope, caps, iam.MemberCommand{UserID: second, RoleID: foreignRole.ID, ExpectedVersion: 3})
	expect(err, biz.CodeNotFound)
	accessRepo, err := NewAccessRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := accessRepo.Resolve(ctx, iam.Resource{Kind: iam.ResourceRole, ID: foreignRole.ID})
	if err != nil || resolved.ID != two.ID || resolved.Kind != "team" {
		t.Fatal("role owner resolution", err)
	}

	work, otherWork, chapter, otherChapter := fixtureID(), fixtureID(), fixtureID(), fixtureID()
	exec(`INSERT INTO project_sets(id,team_id,name,source_language,target_language) VALUES($1,$2,'command work','ja','zh-CN'),($3,$4,'other work','ja','zh-TW')`, work, one.ID, otherWork, two.ID)
	exec(`INSERT INTO projects(id,project_set_id,name) VALUES($1,$2,'command chapter'),($3,$4,'other command chapter')`, chapter, work, otherChapter, otherWork)
	projectCaps := iam.Capabilities{Permissions: iam.DefaultPermissions("project"), ManagementLevel: 500}
	projectScope, otherScope := iam.Scope{Kind: "project", ID: chapter}, iam.Scope{Kind: "project", ID: otherChapter}
	projectRole, err := commands.CreateRole(ctx, projectScope, projectCaps, iam.RoleDraft{Name: "chapter member", Permissions: []string{iam.ReadProject}, ManagementLevel: 150})
	if err != nil {
		t.Fatal(err)
	}
	otherProjectRole, err := commands.CreateRole(ctx, otherScope, projectCaps, iam.RoleDraft{Name: "other chapter member", Permissions: []string{iam.ReadProject}, ManagementLevel: 150})
	if err != nil {
		t.Fatal(err)
	}
	projectMember, err := commands.PutMember(ctx, creator, projectScope, projectCaps, iam.MemberCommand{UserID: second, RoleID: projectRole.ID, ExpectedVersion: 0})
	if err != nil {
		t.Fatal(err)
	}
	otherMember, err := commands.PutMember(ctx, creator, otherScope, projectCaps, iam.MemberCommand{UserID: second, RoleID: otherProjectRole.ID, ExpectedVersion: 0})
	if err != nil {
		t.Fatal(err)
	}
	projectRole, err = commands.EditRole(ctx, creator, projectScope, projectCaps, iam.RoleEditCommand{ID: projectRole.ID, Name: &name, ExpectedVersion: 1})
	if err != nil || projectRole.Version != 2 {
		t.Fatal("project role version/outbox", err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM outbox WHERE project_id=$1 AND kind IN ('role','membership')`, chapter).Scan(&count); err != nil || count != 2 {
		t.Fatal("project management outbox", err, count)
	}
	// A chapter creator cannot exit the team; failure leaves both memberships unchanged.
	ownedRole := fixtureID()
	exec(`INSERT INTO roles(id,scope,project_id,name,template_code,management_level) VALUES($1,'project',$2,'creator','creator',500)`, ownedRole, chapter)
	exec(`UPDATE memberships SET role_id=$1 WHERE id=$2`, ownedRole, projectMember.ID)
	expect(commands.Leave(ctx, biz.Actor{ID: second}, scope, member.Version), biz.CodeConflict)
	var active bool
	if err := pool.QueryRow(ctx, `SELECT active FROM memberships WHERE id=$1`, member.ID).Scan(&active); err != nil || !active {
		t.Fatal("creator refusal revoked team", err)
	}
	exec(`UPDATE memberships SET role_id=$1 WHERE id=$2`, projectRole.ID, projectMember.ID)
	if err := commands.Leave(ctx, biz.Actor{ID: second}, scope, member.Version); err != nil {
		t.Fatal("leave team transaction", err)
	}
	var version int64
	if err := pool.QueryRow(ctx, `SELECT active,version FROM memberships WHERE id=$1`, projectMember.ID).Scan(&active, &version); err != nil || active || version != 2 {
		t.Fatal("team exit did not release own chapter relation", err)
	}
	if err := pool.QueryRow(ctx, `SELECT active,version FROM memberships WHERE id=$1`, otherMember.ID).Scan(&active, &version); err != nil || !active || version != 1 {
		t.Fatal("team exit crossed team boundary", err)
	}
	// Removal by management must release the same overrides as leaving, so rejoining cannot
	// restore authority from a previous team membership. Other teams remain untouched.
	member, err = commands.PutMember(ctx, creator, scope, caps, iam.MemberCommand{UserID: second, RoleID: reader.ID, ExpectedVersion: member.Version + 1})
	if err != nil {
		t.Fatal("restore team before removal", err)
	}
	projectMember, err = commands.PutMember(ctx, creator, projectScope, projectCaps, iam.MemberCommand{UserID: second, RoleID: projectRole.ID, ExpectedVersion: 2})
	if err != nil {
		t.Fatal("restore project before removal", err)
	}
	member, err = commands.PutMember(ctx, creator, scope, caps, iam.MemberCommand{UserID: second, RoleID: reader.ID, Active: &off, ExpectedVersion: member.Version})
	if err != nil || member.Active {
		t.Fatal("remove team member", member, err)
	}
	if err := pool.QueryRow(ctx, `SELECT active,version FROM memberships WHERE id=$1`, projectMember.ID).Scan(&active, &version); err != nil || active || version != projectMember.Version+1 {
		t.Fatal("team removal did not release project override exactly once", active, version, err)
	}
	member, err = commands.PutMember(ctx, creator, scope, caps, iam.MemberCommand{UserID: second, RoleID: reader.ID, ExpectedVersion: member.Version})
	if err != nil || !member.Active {
		t.Fatal("rejoin after team removal", member, err)
	}
	grants, err := accessRepo.Grants(ctx, second, projectScope)
	if err != nil || !grants.Team.Active || grants.Direct.Active || grants.Allows(projectScope, iam.ReadProject) {
		t.Fatal("rejoining restored a removed project override", grants, err)
	}
	if err := pool.QueryRow(ctx, `SELECT active,version FROM memberships WHERE id=$1`, otherMember.ID).Scan(&active, &version); err != nil || !active || version != 1 {
		t.Fatal("team removal crossed team boundary", active, version, err)
	}
	// An error after writing a role must roll the role and its permissions back together.
	var rolledID int64
	err = repo.WithinScope(ctx, scope, func(w iam.ManagementWriter) error {
		role, err := w.CreateRole(ctx, iam.RoleDraft{Name: "rolled back", ManagementLevel: 10, Permissions: []string{iam.ReadProject}})
		if err != nil {
			return err
		}
		rolledID = role.ID
		return &biz.Error{Code: biz.CodeConflict, Message: "synthetic rollback"}
	})
	expect(err, biz.CodeConflict)
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM roles WHERE id=$1`, rolledID).Scan(&count); err != nil || count != 0 {
		t.Fatal("failed command committed role", err)
	}
}
