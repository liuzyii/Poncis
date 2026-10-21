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

func verifyRequestRead(t *testing.T, ctx context.Context, pool *pgxpool.Pool, first int64, second int64) {
	t.Helper()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	team, role, third := fixtureID(), fixtureID(), fixtureID()
	exec(`INSERT INTO usr(id,name,email,password_hash) VALUES($1,'third request','request-read-third@example.invalid','synthetic')`, third)
	exec(`INSERT INTO team(id,name) VALUES($1,'request host')`, team)
	exec(`INSERT INTO role(id,team_id,name,management_level) VALUES($1,$2,'request role',100)`, role, team)
	repo, err := iamdata.NewRequestRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	service, err := iam.NewRequestService(repo)
	if err != nil {
		t.Fatal(err)
	}
	invitee, err := service.ResolveInvitee(ctx, " Request-Read-Third@Example.Invalid ")
	if err != nil || invitee != third {
		t.Fatal("normalized email did not resolve its exact account ID", invitee, err)
	}
	var missingAccount *biz.Error
	if _, err := service.ResolveInvitee(ctx, "missing-invitee@example.invalid"); !errors.As(err, &missingAccount) || missingAccount.Code != biz.CodeNotFound {
		t.Fatal("unknown invitation email swallowed", err)
	}
	teamScope := iam.Scope{Kind: "team", ID: team}
	info, err := service.JoinInfo(ctx, teamScope)
	if err != nil || info.ID != team || info.Kind != "team" || info.Name != "request host" || info.Policy != "approval" {
		t.Fatal("join preview lost the actual team's name or default policy", info, err)
	}
	settings, err := service.Settings(ctx, teamScope)
	if err != nil || settings.Version < 1 || settings.Policy != "approval" || settings.Scope != teamScope {
		t.Fatal("team join policy not read from the team row", err)
	}
	exec(`UPDATE team SET join_policy='closed', version=version+1 WHERE id=$1`, team)
	info, err = service.JoinInfo(ctx, teamScope)
	if err != nil || info.Policy != "closed" || info.Name != "request host" {
		t.Fatal("join preview lost the current team policy", err)
	}
	ids := []int64{fixtureID(), fixtureID(), fixtureID(), fixtureID()}
	exec(`INSERT INTO membership_request(id,kind,team_id,user_id,created_by,role_id,expires_at) VALUES($1,'invitation',$2,$3,$4,$5,app.now_ms()+1209600000)`, ids[0], team, first, second, role)
	exec(`INSERT INTO membership_request(id,kind,team_id,user_id,created_by,role_id,expires_at) VALUES($1,'invitation',$2,$3,$4,$5,app.now_ms()+1209600000)`, ids[1], team, second, first, role)
	exec(`INSERT INTO membership_request(id,kind,team_id,user_id,created_by,status,expires_at,decided_at) VALUES($1,'application',$2,$3,$3,'withdrawn',app.now_ms()+1209600000,app.now_ms())`, ids[2], team, third)
	exec(`INSERT INTO membership_request(id,kind,team_id,user_id,created_by,status,expires_at,decided_at) VALUES($1,'application',$2,$3,$3,'withdrawn',app.now_ms()+1209600000,app.now_ms())`, ids[3], team, first)
	seen := map[int64]iam.MembershipRequest{}
	var after int64
	for {
		page, err := service.ScopeRequests(ctx, teamScope, biz.Page{After: after, Limit: 1})
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range page.Items {
			if _, ok := seen[item.ID]; ok || item.Scope != teamScope {
				t.Fatal("scoped request cursor duplicated/leaked")
			}
			seen[item.ID] = item
		}
		if page.NextCursor == 0 {
			break
		}
		after = page.NextCursor
	}
	if len(seen) != 4 || seen[ids[2]].Status != "withdrawn" || seen[ids[2]].RoleName != nil || seen[ids[0]].DecidedAt != nil || seen[ids[0]].RoleName == nil || *seen[ids[0]].RoleName != "request role" {
		t.Fatal("request status/optional role projection changed", seen)
	}
	inbox, err := service.Inbox(ctx, biz.Actor{ID: first, Admin: true}, biz.Page{Limit: 500})
	if err != nil {
		t.Fatal(err)
	}
	personal := map[int64]bool{}
	for _, item := range inbox.Items {
		personal[item.ID] = true
	}
	if len(personal) != 2 || !personal[ids[0]] || personal[ids[1]] || personal[ids[2]] || !personal[ids[3]] {
		t.Fatal("personal inbox included outgoing invitations or lost own applications", personal)
	}
	// Filtering precedes pagination, so outgoing invitation IDs never consume a personal page.
	var paged []int64
	after = 0
	for {
		page, err := service.Inbox(ctx, biz.Actor{ID: first}, biz.Page{After: after, Limit: 1})
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range page.Items {
			if item.UserID != first {
				t.Fatal("personal cursor exposed another subject", item)
			}
			paged = append(paged, item.ID)
		}
		if page.NextCursor == 0 {
			break
		}
		after = page.NextCursor
	}
	if len(paged) != 2 || paged[0] != ids[0] || paged[1] != ids[3] {
		t.Fatal("personal pagination lost received invitation or own application", paged)
	}
	thirdInbox, err := service.Inbox(ctx, biz.Actor{ID: third}, biz.Page{Limit: 500})
	if err != nil || len(thirdInbox.Items) != 1 || thirdInbox.Items[0].ID != ids[2] {
		t.Fatal("applicant's own history disappeared", thirdInbox, err)
	}
	var missing *biz.Error
	if _, err := service.JoinInfo(ctx, iam.Scope{Kind: "team", ID: fixtureID()}); !errors.As(err, &missing) || missing.Code != biz.CodeNotFound {
		t.Fatal("missing host swallowed", err)
	}
}
