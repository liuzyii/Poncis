package data_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/iam"
	iamdata "poncis/backend/internal/data/postgres/iam"
)

func verifyRequestCommands(t *testing.T, ctx context.Context, pool *pgxpool.Pool) {
	t.Helper()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	expect := func(err error, code biz.Code, reason string) {
		t.Helper()
		var failure *biz.Error
		if !errors.As(err, &failure) || failure.Code != code || (reason != "" && failure.Reason != reason) {
			t.Fatalf("expected %s/%s, got %v", code, reason, err)
		}
	}
	manager, subject, outsider := fixtureID(), fixtureID(), fixtureID()
	exec(`INSERT INTO usr(id,name,email,password_hash) VALUES($1,'request manager','request-command-manager@example.invalid','synthetic'),($2,'request subject','request-command-subject@example.invalid','synthetic'),($3,'request outsider','request-command-outsider@example.invalid','synthetic')`, manager, subject, outsider)
	actor, recipient := biz.Actor{ID: manager, Name: "manager"}, biz.Actor{ID: subject, Name: "subject"}
	teamRepo, err := iamdata.NewTeamRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	teams, err := iam.NewTeamService(teamRepo)
	if err != nil {
		t.Fatal(err)
	}
	team, err := teams.Create(ctx, actor, iam.TeamDraft{Name: "request lifecycle"})
	if err != nil {
		t.Fatal(err)
	}
	scope := iam.Scope{Kind: "team", ID: team.ID}
	caps := iam.Capabilities{Permissions: iam.DefaultPermissions("team"), ManagementLevel: 500}
	var role, creatorRole int64
	if err := pool.QueryRow(ctx, `SELECT id FROM role WHERE team_id=$1 AND template_code='reader'`, team.ID).Scan(&role); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT id FROM role WHERE team_id=$1 AND template_code='creator'`, team.ID).Scan(&creatorRole); err != nil {
		t.Fatal(err)
	}
	repo, err := iamdata.NewRequestRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	commands, err := iam.NewRequestCommandService(repo)
	if err != nil {
		t.Fatal(err)
	}
	requests, err := iam.NewRequestService(repo)
	if err != nil {
		t.Fatal(err)
	}
	expectInbox := func(viewer biz.Actor, wanted int64, present bool) {
		t.Helper()
		inbox, err := requests.Inbox(ctx, viewer, biz.Page{Limit: 500})
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, item := range inbox.Items {
			if item.UserID != viewer.ID {
				t.Fatal("inbox exposed requests of another subject", item)
			}
			found = found || item.ID == wanted
		}
		if found != present {
			t.Fatal("personal request subject contract changed", viewer.ID, wanted, present, inbox.Items)
		}
	}
	exec(`UPDATE usr SET admin=true WHERE id=$1`, manager)
	verifyRequestAccountLocks(t, ctx, pool, repo, scope, manager, subject)
	if err := repo.WithinRequest(ctx, scope, func(w iam.RequestWriter) error {
		grantor, err := w.Grantor(ctx, manager)
		if err != nil {
			return err
		}
		if !grantor.Admin || grantor.Grants.Direct.Exists || grantor.Grants.Team.Exists {
			t.Fatal("admin grantor must carry no role snapshot", grantor)
		}
		adminCaps, ok := grantor.Capabilities(scope)
		if !ok || adminCaps.ManagementLevel != 1000 || len(adminCaps.Permissions) != len(iam.DefaultPermissions("team")) {
			t.Fatal("admin grantor standard capabilities", adminCaps, ok)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	exec(`UPDATE usr SET admin=false WHERE id=$1`, manager)
	var teamVersion int64
	if err := pool.QueryRow(ctx, `SELECT version FROM team WHERE id=$1`, scope.ID).Scan(&teamVersion); err != nil {
		t.Fatal(err)
	}
	exec(`UPDATE team SET join_policy='closed' WHERE id=$1`, scope.ID)
	_, err = commands.Apply(ctx, recipient, scope)
	expect(err, biz.CodeConflict, "join_closed")
	settings, err := teams.Edit(ctx, iam.TeamEdit{ID: scope.ID, JoinPolicy: new("approval"), ExpectedVersion: teamVersion})
	if err != nil || settings.Version != teamVersion+1 {
		t.Fatal("team join policy write/version", err)
	}
	_, err = teams.Edit(ctx, iam.TeamEdit{ID: scope.ID, JoinPolicy: new("closed"), ExpectedVersion: teamVersion})
	expect(err, biz.CodeConflict, "")
	_, err = commands.Invite(ctx, actor, scope, caps, iam.InvitationCommand{UserID: manager, RoleID: role})
	expect(err, biz.CodeConflict, "self_request")
	exec(`UPDATE usr SET needs_reset=true WHERE id=$1`, outsider)
	_, err = commands.Invite(ctx, actor, scope, caps, iam.InvitationCommand{UserID: outsider, RoleID: role})
	expect(err, biz.CodeConflict, "account_ineligible")
	exec(`UPDATE usr SET needs_reset=false WHERE id=$1`, outsider)
	joined, err := commands.Apply(ctx, recipient, scope)
	if err != nil || joined.Joined || joined.Request == nil {
		t.Fatal("approval join did not create a pending request", err, joined)
	}
	application := *joined.Request
	if application.RoleID != nil || application.CreatedBy != subject || application.UserID != subject || application.RoleName != nil || application.ExpiresAt.Sub(application.CreatedAt) != 14*24*time.Hour {
		t.Fatal("application identity/window/defaults", err, application)
	}
	expectInbox(recipient, application.ID, true)
	expectInbox(actor, application.ID, false)
	_, err = commands.Apply(ctx, recipient, scope)
	expect(err, biz.CodeConflict, "pending_request_exists")
	_, err = commands.Decide(ctx, recipient, scope, iam.Capabilities{}, iam.RequestDecision{ID: application.ID, Decision: "accept", RoleID: &role, ExpectedVersion: 1})
	expect(err, biz.CodeConflict, "self_request")
	_, err = commands.Decide(ctx, recipient, scope, iam.Capabilities{}, iam.RequestDecision{ID: application.ID, Decision: "reject", ExpectedVersion: 1})
	expect(err, biz.CodeConflict, "self_request")
	_, err = commands.Decide(ctx, biz.Actor{ID: outsider}, scope, caps, iam.RequestDecision{ID: application.ID, Decision: "withdraw", ExpectedVersion: 1})
	expect(err, biz.CodeForbidden, "")
	_, err = commands.Decide(ctx, actor, scope, caps, iam.RequestDecision{ID: application.ID, Decision: "accept", ExpectedVersion: 2, RoleID: &role})
	expect(err, biz.CodeConflict, "request_version_changed")
	_, err = commands.Decide(ctx, actor, scope, caps, iam.RequestDecision{ID: application.ID, Decision: "accept", ExpectedVersion: 1, RoleID: &creatorRole})
	expect(err, biz.CodeInvalid, "")
	accepted, err := commands.Decide(ctx, actor, scope, caps, iam.RequestDecision{ID: application.ID, Decision: "accept", ExpectedVersion: 1})
	if err != nil || accepted.Status != "accepted" || accepted.Version != 2 || accepted.DecidedAt == nil || accepted.RoleName == nil || accepted.RoleID == nil || *accepted.RoleID != role {
		t.Fatal("application acceptance receipt", err, accepted)
	}
	_, err = commands.Decide(ctx, actor, scope, caps, iam.RequestDecision{ID: application.ID, Decision: "accept", ExpectedVersion: 2, RoleID: &role})
	expect(err, biz.CodeConflict, "request_decided")
	_, err = commands.Invite(ctx, actor, scope, caps, iam.InvitationCommand{UserID: subject, RoleID: role})
	expect(err, biz.CodeConflict, "already_member")
	managementRepo, err := iamdata.NewManagementRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	management, err := iam.NewCommandService(managementRepo)
	if err != nil {
		t.Fatal(err)
	}
	if err := management.Leave(ctx, recipient, scope, 1); err != nil {
		t.Fatal(err)
	}
	invitation, err := commands.Invite(ctx, actor, scope, caps, iam.InvitationCommand{UserID: subject, RoleID: role})
	if err != nil {
		t.Fatal(err)
	}
	expectInbox(actor, invitation.ID, false)
	expectInbox(recipient, invitation.ID, true)
	expectInbox(recipient, application.ID, true)
	// The invitation names its creator's current account, so a later rename is reflected.
	exec(`UPDATE usr SET name='renamed request manager' WHERE id=$1`, manager)
	scoped, err := requests.ScopeRequests(ctx, scope, biz.Page{Limit: 500})
	if err != nil {
		t.Fatal(err)
	}
	foundInvitation := false
	for _, item := range scoped.Items {
		if item.ID == invitation.ID {
			foundInvitation = true
			if item.CreatorName != "renamed request manager" {
				t.Fatal("invitation creator name did not follow the current account", item.CreatorName)
			}
		}
	}
	if !foundInvitation {
		t.Fatal("outgoing team invitation disappeared from management", scoped.Items)
	}
	_, err = commands.Decide(ctx, actor, scope, caps, iam.RequestDecision{ID: invitation.ID, Decision: "reject", ExpectedVersion: 1})
	expect(err, biz.CodeForbidden, "")
	accepted, err = commands.Decide(ctx, recipient, scope, iam.Capabilities{}, iam.RequestDecision{ID: invitation.ID, Decision: "accept", ExpectedVersion: 1, RoleID: &creatorRole})
	if err != nil || accepted.RoleID == nil || *accepted.RoleID != role {
		t.Fatal("invitee replaced promised role or acceptance failed", err)
	}
	var active bool
	var version int64
	var assigned int64
	var count int
	if err := pool.QueryRow(ctx, `SELECT role_id,active,version FROM membership WHERE team_id=$1 AND user_id=$2`, team.ID, subject).Scan(&assigned, &active, &version); err != nil || !active || version != 3 || assigned != role {
		t.Fatal("inactive member revival did not keep one relation", err, version)
	}
	if err := management.Leave(ctx, recipient, scope, 3); err != nil {
		t.Fatal(err)
	}
	invitation, err = commands.Invite(ctx, actor, scope, caps, iam.InvitationCommand{UserID: subject, RoleID: role})
	if err != nil {
		t.Fatal(err)
	}
	exec(`UPDATE membership SET active=false WHERE team_id=$1 AND user_id=$2`, team.ID, manager)
	_, err = commands.Decide(ctx, recipient, scope, iam.Capabilities{}, iam.RequestDecision{ID: invitation.ID, Decision: "accept", ExpectedVersion: 1})
	expect(err, biz.CodeConflict, "inviter_revoked")
	if err := pool.QueryRow(ctx, `SELECT active FROM membership WHERE team_id=$1 AND user_id=$2`, team.ID, subject).Scan(&active); err != nil || active {
		t.Fatal("revoked inviter still granted member", err)
	}
	exec(`UPDATE membership SET active=true WHERE team_id=$1 AND user_id=$2`, team.ID, manager)
	exec(`UPDATE membership_request SET created_at=app.now_ms()-2592000000,expires_at=app.now_ms()-86400000 WHERE id=$1`, invitation.ID)
	_, err = commands.Decide(ctx, recipient, scope, iam.Capabilities{}, iam.RequestDecision{ID: invitation.ID, Decision: "accept", ExpectedVersion: 1})
	expect(err, biz.CodeConflict, "request_expired")
	declined, err := commands.Decide(ctx, recipient, scope, iam.Capabilities{}, iam.RequestDecision{ID: invitation.ID, Decision: "reject", ExpectedVersion: 1})
	if err != nil || declined.Status != "rejected" {
		t.Fatal("expired invitation cannot release pending slot", err)
	}
	invitation, err = commands.Invite(ctx, actor, scope, caps, iam.InvitationCommand{UserID: subject, RoleID: role})
	if err != nil {
		t.Fatal(err)
	}
	withdrawn, err := commands.Decide(ctx, actor, scope, caps, iam.RequestDecision{ID: invitation.ID, Decision: "withdraw", ExpectedVersion: 1})
	if err != nil || withdrawn.Status != "withdrawn" {
		t.Fatal("team management cannot withdraw outgoing invitation", err)
	}
	_, err = management.PutMember(ctx, actor, scope, caps, iam.MemberCommand{UserID: subject, RoleID: role, ExpectedVersion: 4})
	if err != nil {
		t.Fatal(err)
	}
	projectScope := iam.Scope{Kind: "project", ID: fixtureID()}
	_, err = commands.Invite(ctx, actor, projectScope, caps, iam.InvitationCommand{UserID: outsider, RoleID: role})
	expect(err, biz.CodeInvalid, "")
	_, err = commands.Apply(ctx, recipient, projectScope)
	expect(err, biz.CodeInvalid, "")
	_, err = commands.Decide(ctx, actor, projectScope, caps, iam.RequestDecision{ID: application.ID, Decision: "accept", ExpectedVersion: 1, RoleID: &role})
	expect(err, biz.CodeInvalid, "")
	err = repo.WithinRequest(ctx, projectScope, func(iam.RequestWriter) error {
		t.Fatal("project join scope reached its transaction")
		return nil
	})
	expect(err, biz.CodeInvalid, "")
	var rolled int64
	err = repo.WithinRequest(ctx, scope, func(w iam.RequestWriter) error {
		if _, err := w.StoreMember(ctx, outsider, role, true, nil); err != nil {
			return err
		}
		request, err := w.Create(ctx, iam.MembershipRequest{
			Kind: "application", UserID: outsider, CreatedBy: outsider, Status: "pending",
			CreatedAt: w.Now(), ExpiresAt: w.Now().Add(14 * 24 * time.Hour),
		})
		if err != nil {
			return err
		}
		rolled = request.ID
		return &biz.Error{Code: biz.CodeConflict, Message: "synthetic rollback"}
	})
	expect(err, biz.CodeConflict, "")
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM membership WHERE team_id=$1 AND user_id=$2`, team.ID, outsider).Scan(&count); err != nil || count != 0 {
		t.Fatal("failed request committed membership", err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM membership_request WHERE id=$1`, rolled).Scan(&count); err != nil || count != 0 {
		t.Fatal("failed request committed receipt", err)
	}
	// Switching to open joining admits the applicant as a reader and retires only their pending request.
	otherApplicant := fixtureID()
	exec(`INSERT INTO usr(id,name,email,password_hash) VALUES($1,'other applicant','request-command-other@example.invalid','synthetic')`, otherApplicant)
	pending, err := commands.Apply(ctx, biz.Actor{ID: outsider}, scope)
	if err != nil || pending.Request == nil {
		t.Fatal("prepare open-join applicant", pending, err)
	}
	otherPending, err := commands.Apply(ctx, biz.Actor{ID: otherApplicant}, scope)
	if err != nil || otherPending.Request == nil {
		t.Fatal("prepare unrelated applicant", otherPending, err)
	}
	if _, err := teams.Edit(ctx, iam.TeamEdit{ID: scope.ID, JoinPolicy: new("open"), ExpectedVersion: settings.Version}); err != nil {
		t.Fatal(err)
	}
	joined, err = commands.Apply(ctx, biz.Actor{ID: outsider}, scope)
	if err != nil || !joined.Joined || joined.Request != nil {
		t.Fatal("open policy did not join immediately", joined, err)
	}
	if err := pool.QueryRow(ctx, `SELECT role_id,active FROM membership WHERE team_id=$1 AND user_id=$2`, team.ID, outsider).Scan(&assigned, &active); err != nil || assigned != role || !active {
		t.Fatal("open joining did not assign the reader role", assigned, active, err)
	}
	closed, err := requests.Request(ctx, pending.Request.ID)
	if err != nil || closed.Status != "withdrawn" || closed.DecidedAt == nil {
		t.Fatal("open joining left the applicant's pending request", closed, err)
	}
	untouched, err := requests.Request(ctx, otherPending.Request.ID)
	if err != nil || untouched.Status != "pending" || untouched.DecidedAt != nil || untouched.Version != otherPending.Request.Version {
		t.Fatal("open joining changed another applicant's request", untouched, err)
	}
}

func verifyRequestAccountLocks(t *testing.T, ctx context.Context, pool *pgxpool.Pool, repo *iamdata.RequestRepository, scope iam.Scope, manager, subject int64) {
	t.Helper()
	// A separate connection probes account updates while the request transaction holds its
	// eligibility/authority snapshot. The main fixture deliberately uses a single pooled connection.
	probe, err := pgx.ConnectConfig(ctx, pool.Config().ConnConfig.Copy())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = probe.Close(ctx) }()
	if _, err := probe.Exec(ctx, `SET lock_timeout='50ms'`); err != nil {
		t.Fatal(err)
	}
	// Join-policy reads participate in the same team row lock as metadata edits.
	if err := repo.WithinRequest(ctx, scope, func(w iam.RequestWriter) error {
		if _, err := w.JoinPolicy(ctx); err != nil {
			return err
		}
		_, err := probe.Exec(ctx, `UPDATE app.team SET name=name,version=version+1 WHERE id=$1`, scope.ID)
		var failure *pgconn.PgError
		if !errors.As(err, &failure) || failure.Code != "55P03" {
			t.Fatal("team version changed after settings read", err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct {
		name    string
		userID  int64
		grantor bool
		change  string
		restore string
	}{
		{name: "recipient eligibility", userID: subject, change: `UPDATE usr SET disabled=true WHERE id=$1`, restore: `UPDATE usr SET disabled=false WHERE id=$1`},
		{name: "inviter site authority", userID: manager, grantor: true, change: `UPDATE usr SET admin=false WHERE id=$1`, restore: `UPDATE usr SET admin=true WHERE id=$1`},
	} {
		t.Run(row.name, func(t *testing.T) {
			err := repo.WithinRequest(ctx, scope, func(w iam.RequestWriter) error {
				if row.grantor {
					if _, err := w.Grantor(ctx, row.userID); err != nil {
						return err
					}
				} else if _, err := w.Subject(ctx, row.userID); err != nil {
					return err
				}
				_, err := probe.Exec(ctx, row.change, row.userID)
				var failure *pgconn.PgError
				if !errors.As(err, &failure) || failure.Code != "55P03" {
					t.Fatal("account changed after request snapshot but before its transaction finished", err)
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := probe.Exec(ctx, row.change, row.userID); err != nil {
				t.Fatal("finished request kept the account locked", err)
			}
			if _, err := probe.Exec(ctx, row.restore, row.userID); err != nil {
				t.Fatal(err)
			}
		})
	}
}
