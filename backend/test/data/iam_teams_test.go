package data_test

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/iam"
	iamdata "poncis/backend/internal/data/postgres/iam"
)

func verifyTeams(t *testing.T, ctx context.Context, pool *pgxpool.Pool, creator int64) {
	t.Helper()
	repo, err := iamdata.NewTeamRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	service, err := iam.NewTeamService(repo)
	if err != nil {
		t.Fatal(err)
	}
	actor := biz.Actor{ID: creator, Name: "team creator"}
	one, err := service.Create(ctx, actor, iam.TeamDraft{Name: "first real team", Description: "metadata"})
	if err != nil || one.ID == 0 || one.Version != 1 || one.JoinPolicy != "approval" {
		t.Fatal("team creation did not read defaults", err)
	}
	two, err := service.Create(ctx, actor, iam.TeamDraft{Name: "second real team"})
	if err != nil {
		t.Fatal("multiple isolated teams should be allowed", err)
	}
	var roles, permissions, level int
	var active bool
	var member int64
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM role WHERE team_id=$1`, one.ID).Scan(&roles); err != nil || roles != len(iam.RoleTemplates("team")) {
		t.Fatal("default roles missing", err)
	}
	if err := pool.QueryRow(ctx, `SELECT m.id,m.active,r.management_level,(SELECT count(*) FROM role_permission WHERE role_id=r.id) FROM membership m JOIN role r ON r.id=m.role_id WHERE m.team_id=$1 AND m.user_id=$2`, one.ID, creator).Scan(&member, &active, &level, &permissions); err != nil || !active || level != 500 || permissions != len(iam.DefaultPermissions("team")) {
		t.Fatal("creator membership and permissions not atomic", err)
	}
	managementRepo, err := iamdata.NewManagementRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	management, err := iam.NewManagementService(managementRepo)
	if err != nil {
		t.Fatal(err)
	}
	scope := iam.Scope{Kind: "team", ID: one.ID}
	roleRows, err := management.Roles(ctx, scope)
	if err != nil || len(roleRows) != len(iam.RoleTemplates("team")) || roleRows[0].ManagementLevel != 100 || roleRows[len(roleRows)-1].ManagementLevel != 500 || roleRows[len(roleRows)-1].Scope != scope {
		t.Fatal("role read projection/order", err)
	}
	memberRows, err := management.Members(ctx, scope, biz.Page{Limit: 1})
	if err != nil || len(memberRows.Items) != 1 || memberRows.Items[0].ID != member || memberRows.Items[0].Scope != scope {
		t.Fatal("member list scope/pagination", err)
	}
	profiles, err := management.Profiles(ctx, scope)
	if err != nil || len(profiles) != 1 || profiles[0].ID != creator || profiles[0].Email != "first@example.invalid" {
		t.Fatal("member profiles leaked another team", err)
	}
	view, err := management.Access(ctx, scope, creator, iam.Capabilities{Permissions: []string{iam.ReadProject}, ManagementLevel: 500})
	if err != nil || view.Membership == nil || view.Membership.ID != member {
		t.Fatal("own membership missing", err)
	}
	view, err = management.Access(ctx, scope, fixtureID(), iam.Capabilities{})
	if err != nil || view.Membership != nil || view.Capabilities.Permissions == nil {
		t.Fatal("absent explicit membership must remain null", err)
	}
	page, err := service.Teams(ctx, actor, biz.Page{Limit: 500})
	if err != nil {
		t.Fatal(err)
	}
	found := map[int64]bool{}
	for _, team := range page.Items {
		found[team.ID] = true
	}
	if !found[one.ID] || !found[two.ID] {
		t.Fatal("created teams invisible to creator")
	}
	page, err = service.Teams(ctx, biz.Actor{ID: fixtureID()}, biz.Page{Limit: 20})
	if err != nil || page.Items == nil || len(page.Items) != 0 {
		t.Fatal("team list leaked unrelated team", err)
	}
	selected, err := service.CurrentTeam(ctx, actor, two.ID)
	if err != nil || selected.ID != two.ID || selected.JoinPolicy != "approval" {
		t.Fatal("explicit selected team not used", err)
	}
	if _, err := service.CurrentTeam(ctx, biz.Actor{Admin: true}, 0); err != nil {
		t.Fatal("admin default must select one among several team", err)
	}
	var failure *biz.Error
	if _, err := service.CurrentTeam(ctx, biz.Actor{ID: fixtureID()}, one.ID); !errors.As(err, &failure) || failure.Code != biz.CodeNotFound {
		t.Fatal("foreign selected team accessible", err)
	}
	changed := "updated team"
	fresh, err := service.Edit(ctx, iam.TeamEdit{ID: one.ID, Name: &changed, JoinPolicy: new("open"), ExpectedVersion: one.Version})
	if err != nil || fresh.Name != changed || fresh.Description != one.Description || fresh.JoinPolicy != "open" || fresh.Version != one.Version+1 {
		t.Fatal("partial team edit lost metadata", err)
	}
	if _, err := service.Edit(ctx, iam.TeamEdit{ID: one.ID, ExpectedVersion: one.Version}); !errors.As(err, &failure) || failure.Code != biz.CodeConflict {
		t.Fatal("stale team edit accepted", err)
	}
	read, err := service.Team(ctx, one.ID)
	if err != nil || read.Version != fresh.Version {
		t.Fatal("stale edit committed a revision", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE membership SET active=false WHERE id=$1`, member); err != nil {
		t.Fatal(err)
	}
	if _, err := service.CurrentTeam(ctx, actor, one.ID); !errors.As(err, &failure) || failure.Code != biz.CodeNotFound {
		t.Fatal("revoked current team retained", err)
	}
	var before, after int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM team`).Scan(&before); err != nil {
		t.Fatal(err)
	}
	_, err = repo.CreateTeam(ctx, creator, iam.TeamDraft{Name: "must roll back"}, iam.RoleTemplates("team")[:1])
	if err == nil {
		t.Fatal("missing creator template succeeded")
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM team`).Scan(&after); err != nil || after != before {
		t.Fatal("failed team creation left partial data", err)
	}
}
