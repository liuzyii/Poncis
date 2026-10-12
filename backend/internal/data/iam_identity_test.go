package data

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/iam"
	"poncis/backend/internal/data/postgres"
)

func TestIdentityOriginalPasswordLoginPostgres(t *testing.T) {
	dsn := os.Getenv("PONCIS_IDENTITY_TEST_DSN")
	if dsn == "" {
		t.Skip("requires a disposable PONCIS_IDENTITY_TEST_DSN")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil || config.ConnConfig.Database != "poncis_ddd_identity_test" {
		t.Fatal("requires the explicitly named disposable database")
	}
	config.ConnConfig.RuntimeParams["search_path"] = "app,public"
	config.MaxConns = 1
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	var tables int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM pg_tables WHERE schemaname='app'`).Scan(&tables); err != nil || tables != 0 {
		t.Fatal("requires an empty disposable app schema", err)
	}
	if _, err := pool.Exec(ctx, `CREATE SCHEMA IF NOT EXISTS app`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		if _, err := pool.Exec(cleanup, `DROP SCHEMA app CASCADE`); err != nil {
			t.Error("clean disposable schema", err)
		}
	})
	if err := postgres.Initialize(ctx, pool, postgres.Options{Schema: "app"}); err != nil {
		t.Fatal(err)
	}
	repository, err := NewIdentityRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	passwords, err := NewPasswordCodec()
	if err != nil {
		t.Fatal(err)
	}
	tokens, err := NewSessionCodec([]byte("synthetic-session-key-32-bytes-only"))
	if err != nil {
		t.Fatal(err)
	}
	service, err := iam.NewIdentityService(repository, passwords, tokens)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name     string
		password string
	}{
		{name: "six-byte-original", password: "short6"},
		{name: "hundred-byte-original", password: strings.Repeat("p", 100)},
	} {
		t.Run(test.name, func(t *testing.T) {
			execute := func(query string, args ...any) {
				t.Helper()
				if _, err := pool.Exec(ctx, query, args...); err != nil {
					t.Fatal(err)
				}
			}
			deny := func(err error) {
				t.Helper()
				var failure *biz.Error
				if !errors.As(err, &failure) || failure.Code != biz.CodeUnauthorized {
					t.Fatal("invalid credentials must refuse session authority", err)
				}
			}
			id, team, role, membership := fixtureID(), fixtureID(), fixtureID(), fixtureID()
			email := fmt.Sprintf("original-%d@example.invalid", id)
			originalHash := standardPasswordHash(t, test.password)
			execute(`INSERT INTO users(id,name,email,password_hash,password_scheme,admin) VALUES($1,'Original account',$2,$3,$4,true)`, id, email, originalHash, iam.PasswordPBKDF2SHA256)
			execute(`INSERT INTO teams(id,name) VALUES($1,'Original team')`, team)
			execute(`INSERT INTO roles(id,scope,team_id,name,management_level) VALUES($1,'team',$2,'Original role',7)`, role, team)
			execute(`INSERT INTO role_permissions(role_id,permission) VALUES($1,$2)`, role, iam.ReadProject)
			execute(`INSERT INTO memberships(id,user_id,team_id,role_id) VALUES($1,$2,$3,$4)`, membership, id, team, role)
			original, err := repository.Credentials(ctx, email)
			if err != nil {
				t.Fatal(err)
			}
			unchangedCredential := func() {
				t.Helper()
				if current, err := repository.Credentials(ctx, email); err != nil || current != original {
					t.Fatal("login changed the existing credential or account identity", err)
				}
			}
			assertSessionCount := func(want int) {
				t.Helper()
				var count int
				if err := pool.QueryRow(ctx, `SELECT count(*) FROM sessions WHERE user_id=$1`, id).Scan(&count); err != nil || count != want {
					t.Fatalf("session count = %d, want %d: %v", count, want, err)
				}
			}
			_, err = service.Login(ctx, email, "wrong")
			deny(err)
			unchangedCredential()
			assertSessionCount(0)
			for _, state := range []string{"disabled=true", "needs_reset=true"} {
				execute(`UPDATE users SET `+state+` WHERE id=$1`, id)
				_, err := service.Login(ctx, email, test.password)
				deny(err)
				execute(`UPDATE users SET disabled=false,needs_reset=false WHERE id=$1`, id)
				unchangedCredential()
				assertSessionCount(0)
			}
			oldToken, oldDigest, err := tokens.Mint()
			if err != nil {
				t.Fatal(err)
			}
			execute(`INSERT INTO sessions(token_hash,user_id,expires_at) VALUES($1,$2,now()+interval '1 hour')`, oldDigest, id)
			if account, err := service.Authenticate(ctx, oldToken); err != nil || account.ID != id {
				t.Fatal("existing standard password scheme cannot authenticate its session", err)
			}
			_, expiredDigest, err := tokens.Mint()
			if err != nil {
				t.Fatal(err)
			}
			execute(`INSERT INTO sessions(token_hash,user_id,expires_at) VALUES($1,$2,now()-interval '1 hour')`, expiredDigest, id)
			// IssueSession cleans expired rows before inserting. A rejected digest must roll back
			// that cleanup as well, leaving both the expired row and the valid session intact.
			_, err = repository.IssueSession(ctx, original, iam.Session{Hash: []byte("invalid-size"), ExpiresAt: time.Now().Add(time.Hour)})
			if err == nil {
				t.Fatal("invalid session digest unexpectedly committed")
			}
			unchangedCredential()
			assertSessionCount(2)
			if _, err := service.Authenticate(ctx, oldToken); err != nil {
				t.Fatal("failed session transaction revoked the existing session", err)
			}
			login, err := service.Login(ctx, email, test.password)
			if err != nil || login.Account != original.Account {
				t.Fatal("successful original password login changed account identity", err)
			}
			unchangedCredential()
			assertSessionCount(2)
			if login.Token == oldToken {
				t.Fatal("new login reused the existing session token")
			}
			if account, err := service.Authenticate(ctx, login.Token); err != nil || account != original.Account {
				t.Fatal("original password did not issue a usable new session", err)
			}
			if account, err := service.Authenticate(ctx, oldToken); err != nil || account != original.Account {
				t.Fatal("normal login revoked the existing valid session", err)
			}
			// A valid digest must not let a stale credential snapshot issue authority. The
			// expected hash models a prior password; the current stored hash remains untouched.
			stale := original
			stale.Hash = standardPasswordHash(t, "previous-original-password")
			_, err = repository.IssueSession(ctx, stale, iam.Session{Hash: bytes.Repeat([]byte{9}, 32), ExpiresAt: time.Now().Add(time.Hour)})
			deny(err)
			unchangedCredential()
			assertSessionCount(2)
			access, err := NewAccessRepository(pool)
			if err != nil {
				t.Fatal(err)
			}
			grants, err := access.Grants(ctx, id, iam.Scope{Kind: "team", ID: team})
			if err != nil || !grants.Direct.Exists || !grants.Direct.Active || grants.Direct.Level != 7 || !slices.Equal(grants.Direct.Permissions, []string{iam.ReadProject}) {
				t.Fatal("login changed existing membership or permissions", err)
			}
			var retainedRole int64
			if err := pool.QueryRow(ctx, `SELECT role_id FROM memberships WHERE id=$1 AND user_id=$2 AND team_id=$3`, membership, id, team).Scan(&retainedRole); err != nil || retainedRole != role {
				t.Fatal("login replaced the membership identity or its team", err)
			}
			t.Run("administrator-status-and-session-revocation", func(t *testing.T) {
				administrator := biz.Actor{Admin: true}
				grant, revoke := true, false
				// Reassigning the same authority must preserve live sessions and the original hash.
				if account, err := service.UpdateAccount(ctx, administrator, iam.UpdateAccountCommand{ID: id, Admin: &grant}); err != nil || !account.Admin {
					t.Fatal("unchanged administrator flag not stored", err)
				}
				unchangedCredential()
				assertSessionCount(2)
				account, err := service.UpdateAccount(ctx, administrator, iam.UpdateAccountCommand{ID: id, Admin: &revoke})
				if err != nil || account.Admin {
					t.Fatal("administrator revocation not stored", err)
				}
				expected := original
				expected.Account.Admin = false
				if current, err := repository.Credentials(ctx, email); err != nil || current != expected {
					t.Fatal("administrator revocation changed credentials or failed to persist", err)
				}
				assertSessionCount(0)
				for _, token := range []string{oldToken, login.Token} {
					_, err := service.Authenticate(ctx, token)
					deny(err)
				}
				demotedLogin, err := service.Login(ctx, email, test.password)
				if err != nil || demotedLogin.Account.Admin {
					t.Fatal("new login retained revoked authority", err)
				}
				account, err = service.UpdateAccount(ctx, administrator, iam.UpdateAccountCommand{ID: id, Admin: &grant})
				if err != nil || !account.Admin {
					t.Fatal("administrator promotion not stored", err)
				}
				unchangedCredential()
				assertSessionCount(0)
				_, err = service.Authenticate(ctx, demotedLogin.Token)
				deny(err)
				promotedLogin, err := service.Login(ctx, email, test.password)
				if err != nil || !promotedLogin.Account.Admin {
					t.Fatal("new login did not receive promoted site authority", err)
				}
				unchangedCredential()
				assertSessionCount(1)
			})
		})
	}
}

func verifyIdentitySessions(t *testing.T, ctx context.Context, pool *pgxpool.Pool) {
	t.Helper()
	repository, err := NewIdentityRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	passwords, err := NewPasswordCodec()
	if err != nil {
		t.Fatal(err)
	}
	tokens, err := NewSessionCodec([]byte("synthetic-session-key-32-bytes-only"))
	if err != nil {
		t.Fatal(err)
	}
	service, err := iam.NewIdentityService(repository, passwords, tokens)
	if err != nil {
		t.Fatal(err)
	}
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	deny := func(err error, code biz.Code) {
		t.Helper()
		var failure *biz.Error
		if !errors.As(err, &failure) || failure.Code != code {
			t.Fatalf("wanted %s: %v", code, err)
		}
	}
	administrator := biz.Actor{Admin: true}
	account, err := service.CreateAccount(ctx, administrator, iam.CreateAccountCommand{Name: "Identity subject", Email: "IDENTITY@example.com", Password: "original-pass"})
	if err != nil || account.Email != "identity@example.com" {
		t.Fatal("creation or email normalization failed", err)
	}
	_, err = service.CreateAccount(ctx, administrator, iam.CreateAccountCommand{Name: "Email owner", Email: "taken@example.com", Password: "another-pass"})
	if err != nil {
		t.Fatal(err)
	}
	login, err := service.Login(ctx, "IDENTITY@example.com", "original-pass")
	if err != nil {
		t.Fatal(err)
	}
	second, err := service.Login(ctx, "identity@example.com", "original-pass")
	if err != nil {
		t.Fatal(err)
	}
	if login.Token == second.Token {
		t.Fatal("logins reused a session token")
	}
	authenticated, err := service.Authenticate(ctx, login.Token)
	if err != nil || authenticated.ID != account.ID {
		t.Fatal("new session cannot authenticate", err)
	}
	var stored []byte
	if err := pool.QueryRow(ctx, `SELECT token_hash FROM sessions WHERE token_hash=$1`, tokens.Digest(login.Token)).Scan(&stored); err != nil || len(stored) != 32 {
		t.Fatal("stored token is not the HMAC digest")
	}
	actor := biz.Actor{ID: account.ID}
	duplicate, name := "taken@example.com", "Should not persist"
	_, err = service.EditProfile(ctx, actor, iam.ProfileCommand{Name: &name, Email: &duplicate, CurrentPassword: "original-pass"})
	deny(err, biz.CodeConflict)
	current, err := repository.Credentials(ctx, "identity@example.com")
	if err != nil || current.Account.Name != "Identity subject" {
		t.Fatal("email conflict partially changed profile")
	}
	newEmail := " renamed@example.com "
	_, err = service.EditProfile(ctx, actor, iam.ProfileCommand{Email: &newEmail, CurrentPassword: "wrong"})
	deny(err, biz.CodeInvalid)
	_, err = service.EditProfile(ctx, actor, iam.ProfileCommand{Email: &newEmail, CurrentPassword: "original-pass"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Authenticate(ctx, login.Token); err != nil {
		t.Fatal("profile edit incorrectly revoked credentials")
	}
	err = service.ChangePassword(ctx, actor, iam.PasswordCommand{CurrentPassword: "wrong", Password: "replacement-pass"})
	deny(err, biz.CodeInvalid)
	if _, err := service.Authenticate(ctx, second.Token); err != nil {
		t.Fatal("rejected password change revoked a session")
	}
	err = service.ChangePassword(ctx, actor, iam.PasswordCommand{CurrentPassword: "original-pass", Password: "replacement-pass"})
	if err != nil {
		t.Fatal(err)
	}
	for _, token := range []string{login.Token, second.Token} {
		_, err := service.Authenticate(ctx, token)
		deny(err, biz.CodeUnauthorized)
	}
	_, err = repository.IssueSession(ctx, current, iam.Session{Hash: []byte("stale-proof"), ExpiresAt: time.Now().Add(time.Hour)})
	deny(err, biz.CodeUnauthorized)
	_, err = service.Login(ctx, "renamed@example.com", "original-pass")
	deny(err, biz.CodeUnauthorized)
	active, err := service.Login(ctx, "renamed@example.com", "replacement-pass")
	if err != nil {
		t.Fatal(err)
	}
	if err := service.Logout(ctx, active.Token); err != nil {
		t.Fatal(err)
	}
	_, err = service.Authenticate(ctx, active.Token)
	deny(err, biz.CodeUnauthorized)
	active, err = service.Login(ctx, "renamed@example.com", "replacement-pass")
	if err != nil {
		t.Fatal(err)
	}
	exec(`UPDATE sessions SET expires_at=now()-interval '1 second' WHERE token_hash=$1`, tokens.Digest(active.Token))
	_, err = service.Authenticate(ctx, active.Token)
	deny(err, biz.CodeUnauthorized)
	active, err = service.Login(ctx, "renamed@example.com", "replacement-pass")
	if err != nil {
		t.Fatal(err)
	}
	var count int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM sessions WHERE user_id=$1`, account.ID).Scan(&count); err != nil || count != 1 {
		t.Fatal("expired sessions accumulated")
	}
	for _, state := range []string{"disabled=true", "needs_reset=true", "disabled=true,is_placeholder=true", "password_scheme='unknown',needs_reset=true"} {
		exec(`UPDATE users SET disabled=false,needs_reset=false,is_placeholder=false,password_scheme=$2 WHERE id=$1`, account.ID, iam.PasswordPBKDF2SHA256)
		active, err = service.Login(ctx, "renamed@example.com", "replacement-pass")
		if err != nil {
			t.Fatal("restored account cannot issue a session before testing revocation", err)
		}
		exec(`UPDATE users SET `+state+` WHERE id=$1`, account.ID)
		_, err := service.Login(ctx, "renamed@example.com", "replacement-pass")
		deny(err, biz.CodeUnauthorized)
		_, err = service.Authenticate(ctx, active.Token)
		deny(err, biz.CodeUnauthorized)
	}
	exec(`UPDATE users SET disabled=false,needs_reset=false,is_placeholder=false,password_scheme=$2 WHERE id=$1`, account.ID, iam.PasswordPBKDF2SHA256)
	off := true
	_, err = service.UpdateAccount(ctx, biz.Actor{ID: account.ID, Admin: true}, iam.UpdateAccountCommand{ID: account.ID, Disabled: &off})
	deny(err, biz.CodeConflict)
	_, err = service.UpdateAccount(ctx, actor, iam.UpdateAccountCommand{ID: account.ID, Disabled: &off})
	deny(err, biz.CodeForbidden)
	_, err = service.Login(ctx, "missing@example.com", "replacement-pass")
	deny(err, biz.CodeUnauthorized)
}
