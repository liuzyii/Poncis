package data

import (
	"context"
	"encoding/json"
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
	memory := resultTestStore(t)
	repository, err := NewIdentityRepository(pool, memory)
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
			execute(`INSERT INTO usr(id,name,email,password_hash,password_scheme,admin) VALUES($1,'Original account',$2,$3,$4,true)`, id, email, originalHash, iam.PasswordPBKDF2SHA256)
			execute(`INSERT INTO team(id,name) VALUES($1,'Original team')`, team)
			execute(`INSERT INTO role(id,team_id,name,management_level) VALUES($1,$2,'Original role',7)`, role, team)
			execute(`INSERT INTO role_permission(role_id,permission) VALUES($1,$2)`, role, iam.ReadProject)
			execute(`INSERT INTO membership(id,user_id,team_id,role_id) VALUES($1,$2,$3,$4)`, membership, id, team, role)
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
			_, err = service.Login(ctx, email, "wrong")
			deny(err)
			unchangedCredential()
			change := func(mutate func(*iam.Credentials)) {
				t.Helper()
				if err := repository.Within(ctx, func(w iam.AccountWriter) error {
					credentials, err := w.Account(ctx, id)
					if err != nil {
						return err
					}
					mutate(&credentials)
					_, err = w.StoreAccount(ctx, credentials)
					return err
				}); err != nil {
					t.Fatal(err)
				}
			}
			for _, mutate := range []func(*iam.Credentials){
				func(c *iam.Credentials) { c.Account.Disabled = true },
				func(c *iam.Credentials) { c.NeedsReset = true },
			} {
				change(mutate)
				_, err := service.Login(ctx, email, test.password)
				deny(err)
				change(func(c *iam.Credentials) { c.Account.Disabled, c.NeedsReset = false, false })
				unchangedCredential()
			}
			oldToken, oldDigest, err := tokens.Mint()
			if err != nil {
				t.Fatal(err)
			}
			if _, err := repository.IssueSession(ctx, original, iam.Session{Hash: oldDigest, ExpiresAt: time.Now().Add(time.Hour)}); err != nil {
				t.Fatal(err)
			}
			if account, err := service.Authenticate(ctx, oldToken); err != nil || account.ID != id {
				t.Fatal("existing standard password scheme cannot authenticate its session", err)
			}
			_, err = repository.IssueSession(ctx, original, iam.Session{Hash: []byte("invalid-size"), ExpiresAt: time.Now().Add(time.Hour)})
			deny(err)
			_, expiredDigest, err := tokens.Mint()
			if err != nil {
				t.Fatal(err)
			}
			_, err = repository.IssueSession(ctx, original, iam.Session{Hash: expiredDigest, ExpiresAt: time.Now().Add(-time.Hour)})
			deny(err)
			if _, found, err := memory.Get(ctx, sessionKey(expiredDigest)); err != nil || found {
				t.Fatal("expired authority stored in Redis", err)
			}
			unchangedCredential()
			if _, err := service.Authenticate(ctx, oldToken); err != nil {
				t.Fatal("rejected session issuance revoked the existing session", err)
			}
			login, err := service.Login(ctx, email, test.password)
			if err != nil || login.Account != original.Account {
				t.Fatal("successful original password login changed account identity", err)
			}
			unchangedCredential()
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
			_, err = repository.IssueSession(ctx, stale, iam.Session{Hash: tokens.Digest("stale-credential-proof"), ExpiresAt: time.Now().Add(time.Hour)})
			deny(err)
			unchangedCredential()
			access, err := NewAccessRepository(pool)
			if err != nil {
				t.Fatal(err)
			}
			grants, err := access.Grants(ctx, id, iam.Scope{Kind: "team", ID: team})
			if err != nil || !grants.Direct.Exists || !grants.Direct.Active || grants.Direct.Level != 7 || !slices.Equal(grants.Direct.Permissions, []string{iam.ReadProject}) {
				t.Fatal("login changed existing membership or permissions", err)
			}
			var retainedRole int64
			if err := pool.QueryRow(ctx, `SELECT role_id FROM membership WHERE id=$1 AND user_id=$2 AND team_id=$3`, membership, id, team).Scan(&retainedRole); err != nil || retainedRole != role {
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
				for _, token := range []string{oldToken, login.Token} {
					if _, err := service.Authenticate(ctx, token); err != nil {
						t.Fatal("unchanged authority revoked a session", err)
					}
				}
				account, err := service.UpdateAccount(ctx, administrator, iam.UpdateAccountCommand{ID: id, Admin: &revoke})
				if err != nil || account.Admin {
					t.Fatal("administrator revocation not stored", err)
				}
				expected := original
				expected.Account.Admin = false
				if current, err := repository.Credentials(ctx, email); err != nil || current != expected {
					t.Fatal("administrator revocation changed credentials or failed to persist", err)
				}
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
				for _, token := range []string{oldToken, login.Token} {
					_, err := service.Authenticate(ctx, token)
					deny(err)
				}
				_, err = service.Authenticate(ctx, demotedLogin.Token)
				deny(err)
				promotedLogin, err := service.Login(ctx, email, test.password)
				if err != nil || !promotedLogin.Account.Admin {
					t.Fatal("new login did not receive promoted site authority", err)
				}
				unchangedCredential()
			})
		})
	}
}

func verifyIdentitySessions(t *testing.T, ctx context.Context, pool *pgxpool.Pool) {
	t.Helper()
	memory := resultTestStore(t)
	repository, err := NewIdentityRepository(pool, memory)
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
	stored, found, err := memory.Get(ctx, sessionKey(tokens.Digest(login.Token)))
	if err != nil || !found || strings.Contains(string(stored), login.Token) {
		t.Fatal("Redis session must contain only account identity", err)
	}
	var value sessionValue
	if err := json.Unmarshal(stored, &value); err != nil || value.UserID != account.ID {
		t.Fatal("invalid Redis authority", err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(stored, &fields); err != nil || len(fields) != 1 || fields["user_id"] == nil {
		t.Fatal("Redis authority must not mirror credentials or public account metadata", err)
	}
	var sessionTables int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM pg_tables WHERE schemaname='app' AND tablename='session'`).Scan(&sessionTables); err != nil || sessionTables != 0 {
		t.Fatal("session table must not exist", err)
	}
	other, err := NewIdentityRepository(pool, resultTestStore(t))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := other.Authenticate(ctx, tokens.Digest(login.Token)); err != nil || got.ID != account.ID {
		t.Fatal("session unavailable to another service client", err)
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
	if got, err := service.Authenticate(ctx, login.Token); err != nil || got.Email != "renamed@example.com" {
		t.Fatal("profile edit must preserve authority and expose current account fields", err)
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
	_, err = repository.IssueSession(ctx, current, iam.Session{Hash: tokens.Digest("stale-proof"), ExpiresAt: time.Now().Add(time.Hour)})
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
	if err := service.Logout(ctx, active.Token); err != nil {
		t.Fatal("repeated logout must succeed", err)
	}
	current, err = repository.Credentials(ctx, "renamed@example.com")
	if err != nil {
		t.Fatal(err)
	}
	shortToken, shortDigest, err := tokens.Mint()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repository.IssueSession(ctx, current, iam.Session{Hash: shortDigest, ExpiresAt: time.Now().Add(150 * time.Millisecond)}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	_, err = service.Authenticate(ctx, shortToken)
	deny(err, biz.CodeUnauthorized)
	change := func(mutate func(*iam.Credentials)) {
		t.Helper()
		if err := repository.Within(ctx, func(w iam.AccountWriter) error {
			credentials, err := w.Account(ctx, account.ID)
			if err != nil {
				return err
			}
			mutate(&credentials)
			_, err = w.StoreAccount(ctx, credentials)
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	restore := func(c *iam.Credentials) {
		c.Account.Disabled, c.NeedsReset, c.Scheme = false, false, iam.PasswordPBKDF2SHA256
	}
	for _, mutate := range []func(*iam.Credentials){
		func(c *iam.Credentials) { c.Account.Disabled = true },
		func(c *iam.Credentials) { c.NeedsReset = true },
		func(c *iam.Credentials) { c.Scheme, c.NeedsReset = "unknown", true },
	} {
		active, err = service.Login(ctx, "renamed@example.com", "replacement-pass")
		if err != nil {
			t.Fatal("restored account cannot issue a session before testing revocation", err)
		}
		change(mutate)
		_, err := service.Login(ctx, "renamed@example.com", "replacement-pass")
		deny(err, biz.CodeUnauthorized)
		_, err = service.Authenticate(ctx, active.Token)
		deny(err, biz.CodeUnauthorized)
		change(restore)
		_, err = service.Authenticate(ctx, active.Token)
		deny(err, biz.CodeUnauthorized)
	}
	off := true
	_, err = service.UpdateAccount(ctx, biz.Actor{ID: account.ID, Admin: true}, iam.UpdateAccountCommand{ID: account.ID, Disabled: &off})
	deny(err, biz.CodeConflict)
	_, err = service.UpdateAccount(ctx, actor, iam.UpdateAccountCommand{ID: account.ID, Disabled: &off})
	deny(err, biz.CodeForbidden)
	_, err = service.Login(ctx, "missing@example.com", "replacement-pass")
	deny(err, biz.CodeUnauthorized)
	rollbackLogin, err := service.Login(ctx, "renamed@example.com", "replacement-pass")
	if err != nil {
		t.Fatal(err)
	}
	rollback := errors.New("rollback account authority change")
	err = repository.Within(ctx, func(w iam.AccountWriter) error {
		credentials, err := w.Account(ctx, account.ID)
		if err != nil {
			return err
		}
		credentials.Account.Admin = !credentials.Account.Admin
		if _, err := w.StoreAccount(ctx, credentials); err != nil {
			return err
		}
		return rollback
	})
	if !errors.Is(err, rollback) {
		t.Fatal("authority change failed to roll back", err)
	}
	if got, err := repository.Credentials(ctx, "renamed@example.com"); err != nil || got.Account.Admin {
		t.Fatal("rolled back sensitive account change persisted", err)
	}
	_, err = service.Authenticate(ctx, rollbackLogin.Token)
	deny(err, biz.CodeUnauthorized)
	rollbackLogin, err = service.Login(ctx, "renamed@example.com", "replacement-pass")
	if err != nil {
		t.Fatal("conservative logout must allow a fresh login after SQL rollback", err)
	}
	broken := resultTestStore(t)
	if err := broken.Close(); err != nil {
		t.Fatal(err)
	}
	unavailable, err := NewIdentityRepository(pool, broken)
	if err != nil {
		t.Fatal(err)
	}
	_, err = unavailable.Authenticate(ctx, tokens.Digest(rollbackLogin.Token))
	deny(err, biz.CodeUnavailable)
	deny(unavailable.EndSession(ctx, tokens.Digest(rollbackLogin.Token)), biz.CodeUnavailable)
	credentials, err := repository.Credentials(ctx, "renamed@example.com")
	if err != nil {
		t.Fatal(err)
	}
	_, err = unavailable.IssueSession(ctx, credentials, iam.Session{Hash: tokens.Digest("redis-unavailable-proof"), ExpiresAt: time.Now().Add(time.Hour)})
	deny(err, biz.CodeUnavailable)
	err = unavailable.Within(ctx, func(w iam.AccountWriter) error {
		original, err := w.Account(ctx, account.ID)
		if err != nil {
			return err
		}
		original.Account.Admin = true
		_, err = w.StoreAccount(ctx, original)
		return err
	})
	deny(err, biz.CodeUnavailable)
	if got, err := repository.Credentials(ctx, "renamed@example.com"); err != nil || got.Account.Admin {
		t.Fatal("Redis revocation failure permitted a sensitive account update", err)
	}
	if _, err := service.Authenticate(ctx, rollbackLogin.Token); err != nil {
		t.Fatal("failed Redis issuance changed the account or existing authority", err)
	}

}

func TestIdentityMissingSessionStoreFailsClosed(t *testing.T) {
	repository := &IdentityRepository{}
	check := func(err error) {
		t.Helper()
		var failure *biz.Error
		if !errors.As(err, &failure) || failure.Code != biz.CodeUnavailable {
			t.Fatal("session methods must not fall back to PostgreSQL", err)
		}
	}
	_, err := repository.IssueSession(context.Background(), iam.Credentials{}, iam.Session{})
	check(err)
	_, err = repository.Authenticate(context.Background(), make([]byte, 32))
	check(err)
	check(repository.EndSession(context.Background(), make([]byte, 32)))
}
