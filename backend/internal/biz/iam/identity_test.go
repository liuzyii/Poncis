package iam

import (
	"context"
	"errors"
	"poncis/backend/internal/biz"
	"strings"
	"testing"
	"time"
)

type identityFixture struct {
	value         Credentials
	failure       error
	lookups       int
	issued        int
	session       Session
	expected      Credentials
	stored        int
	authenticated int
}

func (f *identityFixture) Credentials(context.Context, string) (Credentials, error) {
	f.lookups++
	return f.value, f.failure
}
func (f *identityFixture) IssueSession(_ context.Context, expected Credentials, s Session) (Account, error) {
	f.issued++
	f.session, f.expected = s, expected
	if len(s.Hash) == 0 || s.ExpiresAt.IsZero() {
		return Account{}, errors.New("empty session")
	}
	return f.value.Account, f.failure
}
func (f *identityFixture) Authenticate(context.Context, []byte) (Account, error) {
	f.authenticated++
	return f.value.Account, f.failure
}
func (f *identityFixture) EndSession(context.Context, []byte) error { return f.failure }
func (f *identityFixture) CreateAccount(_ context.Context, in NewAccount) (Account, error) {
	f.stored++
	return Account{ID: 681154065, Name: in.Name, Email: in.Email, Admin: in.Admin}, f.failure
}
func (f *identityFixture) Accounts(context.Context, biz.Page) ([]Account, error) {
	return []Account{f.value.Account}, f.failure
}
func (f *identityFixture) Within(ctx context.Context, command func(AccountWriter) error) error {
	copy := *f
	if err := command(&copy); err != nil {
		return err
	}
	*f = copy
	return nil
}
func (f *identityFixture) Account(context.Context, int64) (Credentials, error) {
	return f.value, f.failure
}
func (f *identityFixture) StoreAccount(_ context.Context, value Credentials) (Account, error) {
	f.stored++
	f.value = value
	return value.Account, f.failure
}

type passwordFixture struct {
	matches int
	hashes  int
	failure error
}

func (f *passwordFixture) Hash(password string) (string, error) {
	f.hashes++
	return "hash:" + password, f.failure
}
func (f *passwordFixture) Matches(hash string, password string) bool {
	f.matches++
	return hash != "" && hash == "hash:"+password
}

type sessionFixture struct{}

func (sessionFixture) Mint() (string, []byte, error) {
	return strings.Repeat("t", 43), []byte("digest"), nil
}
func (sessionFixture) Digest(string) []byte { return []byte("digest") }

func identitySubject(t *testing.T) (*IdentityService, *identityFixture, *passwordFixture) {
	t.Helper()
	repo := &identityFixture{value: Credentials{Account: Account{ID: 1544389240, Name: "Editor", Email: "editor@example.com"}, Hash: "hash:old-password-123", Scheme: PasswordPBKDF2SHA256}}
	passwords := &passwordFixture{}
	service, err := NewIdentityService(repo, passwords, sessionFixture{})
	if err != nil {
		t.Fatal(err)
	}
	return service, repo, passwords
}
func requireIdentityError(t *testing.T, err error, code biz.Code) {
	t.Helper()
	var failure *biz.Error
	if !errors.As(err, &failure) || failure.Code != code {
		t.Fatalf("wanted %s: %v", code, err)
	}
}

func TestNewPasswordCharacterPolicyAcrossCommands(t *testing.T) {
	const lengthError = "密码长度应为 6 到 16 个字符。"
	const formatError = "密码只允许英文字母、数字和常见半角符号，不含空格。"
	cases := []struct {
		name      string
		password  string
		wantError string
	}{
		{"empty", "", lengthError},
		{"five ASCII", "abcde", lengthError},
		{"six ASCII", "abcdef", ""},
		{"symbols", "A1&b2!", ""},
		{"sixteen ASCII", strings.Repeat("a", 16), ""},
		{"seventeen ASCII", strings.Repeat("a", 17), lengthError},
		{"six Chinese", "春夏秋冬日月", formatError},
		{"six emoji", strings.Repeat("🙂", 6), formatError},
		{"sixteen Chinese", strings.Repeat("汉", 16), formatError},
		{"sixteen emoji", strings.Repeat("🙂", 16), formatError},
		{"spaces", " pass ", formatError},
		{"embedded spaces", "abc 123", formatError},
		{"newline", "abc\n123", formatError},
		{"tab", "abc\t123", formatError},
		{"full-width letters", "ａｂｃ123", formatError},
		{"invalid UTF8", string([]byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff}), formatError},
	}
	for _, test := range cases {
		for _, command := range []string{"create", "reset", "change"} {
			t.Run(test.name+"/"+command, func(t *testing.T) {
				service, repository, passwords := identitySubject(t)
				var err error
				switch command {
				case "create":
					_, err = service.CreateAccount(context.Background(), biz.Actor{ID: 20, Admin: true}, CreateAccountCommand{Name: "Reader", Email: "reader@example.com", Password: test.password})
				case "reset":
					_, err = service.UpdateAccount(context.Background(), biz.Actor{ID: 20, Admin: true}, UpdateAccountCommand{ID: repository.value.Account.ID, Password: &test.password})
				case "change":
					err = service.ChangePassword(context.Background(), biz.Actor{ID: repository.value.Account.ID}, PasswordCommand{CurrentPassword: "old-password-123", Password: test.password})
				}
				if test.wantError != "" {
					requireIdentityError(t, err, biz.CodeInvalid)
					if err.Error() != test.wantError || repository.stored != 0 || passwords.hashes != 0 {
						t.Fatal("invalid password must report characters and never reach hashing/storage", err)
					}
					return
				}
				if err != nil || passwords.hashes != 1 || repository.stored != 1 {
					t.Fatal("valid character boundary rejected", err)
				}
				if command != "create" && repository.value.Hash != "hash:"+test.password {
					t.Fatal("password was trimmed or normalized")
				}
			})
		}
	}
}

func TestLoginRejectsUnusableAccountsWithoutMintingAuthority(t *testing.T) {
	cases := []struct {
		name  string
		alter func(*identityFixture)
	}{
		{"unknown", func(f *identityFixture) { f.value = Credentials{}; f.failure = &biz.Error{Code: biz.CodeNotFound} }},
		{"disabled", func(f *identityFixture) { f.value.Account.Disabled = true }},
		{"placeholder", func(f *identityFixture) { f.value.Account.IsPlaceholder = true }},
		{"reset", func(f *identityFixture) { f.value.NeedsReset = true }},
		{"unsupported scheme", func(f *identityFixture) { f.value.Scheme = "legacy" }},
		{"bcrypt", func(f *identityFixture) { f.value.Scheme = "bcrypt" }},
		{"scrypt", func(f *identityFixture) { f.value.Scheme = "scrypt" }},
		{"wrong password", func(f *identityFixture) { f.value.Hash = "hash:other-password" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, f, p := identitySubject(t)
			tc.alter(f)
			_, err := s.Login(context.Background(), "editor@example.com", "old-password-123")
			requireIdentityError(t, err, biz.CodeUnauthorized)
			if f.issued != 0 || p.matches != 1 || p.hashes != 0 || f.stored != 0 {
				t.Fatal("rejected login skipped credential comparison or issued a session")
			}
		})
	}
	s, f, _ := identitySubject(t)
	failure := errors.New("database unavailable")
	f.failure = failure
	if _, err := s.Login(context.Background(), "editor@example.com", "old-password-123"); !errors.Is(err, failure) {
		t.Fatal("database outage became wrong-password response")
	}
}
func TestLoginSessionAndInputBounds(t *testing.T) {
	s, f, _ := identitySubject(t)
	before := time.Now().UTC()
	result, err := s.Login(context.Background(), "editor@example.com", "old-password-123")
	if err != nil || result.Account.ID != 1544389240 || len(result.Token) != 43 || f.issued != 1 || result.ExpiresAt.Before(before.Add(24*time.Hour)) || result.ExpiresAt.After(time.Now().Add(24*time.Hour)) {
		t.Fatalf("session contract changed: %+v %v", result, err)
	}
	queries := f.lookups
	_, err = s.Login(context.Background(), "editor@example.com", strings.Repeat("x", 1025))
	requireIdentityError(t, err, biz.CodeUnauthorized)
	if f.lookups != queries {
		t.Fatal("oversized input reached credential query")
	}
	_, err = s.Authenticate(context.Background(), "bad")
	requireIdentityError(t, err, biz.CodeUnauthorized)
	if f.authenticated != 0 {
		t.Fatal("malformed token queried sessions")
	}
}

func TestLoginPreservesOriginalPBKDF2Credentials(t *testing.T) {
	for _, password := range []string{"short6", strings.Repeat("p", 100), "旧密码🙂123"} {
		t.Run(password[:6], func(t *testing.T) {
			s, repository, passwords := identitySubject(t)
			repository.value.Hash = "hash:" + password
			if _, err := s.Login(context.Background(), "editor@example.com", password); err != nil {
				t.Fatal("existing password could not log in", err)
			}
			if repository.issued != 1 || passwords.hashes != 0 || repository.stored != 0 || repository.expected != repository.value {
				t.Fatal("login must keep the original credentials unchanged")
			}
		})
	}
}
func TestAccountManagementSeparatesSelfChangesFromAdministration(t *testing.T) {
	s, f, _ := identitySubject(t)
	off := true
	password := "new-password-123"
	_, err := s.UpdateAccount(context.Background(), biz.Actor{ID: int64(1544389240)}, UpdateAccountCommand{ID: int64(3363671541), Password: &password})
	requireIdentityError(t, err, biz.CodeForbidden)
	_, err = s.UpdateAccount(context.Background(), biz.Actor{ID: 1544389240}, UpdateAccountCommand{ID: 1544389240, Disabled: &off})
	requireIdentityError(t, err, biz.CodeForbidden)
	_, err = s.UpdateAccount(context.Background(), biz.Actor{ID: 1544389240, Admin: true}, UpdateAccountCommand{ID: 1544389240, Disabled: &off})
	requireIdentityError(t, err, biz.CodeConflict)
	if f.stored != 0 {
		t.Fatal("rejected administration wrote an account")
	}
	_, err = s.CreateAccount(context.Background(), biz.Actor{ID: 1544389240}, CreateAccountCommand{Name: "Another", Email: "a@example.com", Password: password})
	requireIdentityError(t, err, biz.CodeForbidden)
	_, err = s.Accounts(context.Background(), biz.Actor{ID: 1544389240}, biz.Page{Limit: 10})
	requireIdentityError(t, err, biz.CodeForbidden)
	for _, limit := range []int{0, -1, 501} {
		_, err := s.Accounts(context.Background(), biz.Actor{ID: int64(3468633482), Admin: true}, biz.Page{Limit: limit})
		requireIdentityError(t, err, biz.CodeInvalid)
	}
	_, err = s.UpdateAccount(context.Background(), biz.Actor{ID: 1544389240}, UpdateAccountCommand{ID: 1544389240, Password: &password})
	requireIdentityError(t, err, biz.CodeForbidden)
	_, err = s.UpdateAccount(context.Background(), biz.Actor{ID: 3468633482, Admin: true}, UpdateAccountCommand{ID: 1544389240, Password: &password})
	if err != nil || f.value.Hash != "hash:"+password || f.value.NeedsReset {
		t.Fatal("administrator password reset failed")
	}
}

func TestAdministratorStatusChangesPreserveCredentials(t *testing.T) {
	service, repo, passwords := identitySubject(t)
	ctx := context.Background()
	actor := biz.Actor{ID: 20, Admin: true}
	original := repo.value
	for _, admin := range []bool{true, false} {
		account, err := service.UpdateAccount(ctx, actor, UpdateAccountCommand{ID: original.Account.ID, Admin: &admin})
		if err != nil || account.Admin != admin || repo.value.Account.Admin != admin {
			t.Fatal("administrator status not stored", admin, account, err)
		}
		expected := original
		expected.Account.Admin = admin
		if repo.value != expected || passwords.hashes != 0 || passwords.matches != 0 || repo.issued != 0 {
			t.Fatal("administrator status changed credentials or issued a session", repo)
		}
	}
	if repo.stored != 2 {
		t.Fatal("administrator status did not write once per command", repo.stored)
	}
}

func TestAdministratorStatusRequiresAuthorityAndPreventsSelfRevocation(t *testing.T) {
	service, repo, passwords := identitySubject(t)
	ctx := context.Background()
	grant, revoke := true, false
	_, err := service.UpdateAccount(ctx, biz.Actor{ID: 20}, UpdateAccountCommand{ID: repo.value.Account.ID, Admin: &grant})
	requireIdentityError(t, err, biz.CodeForbidden)
	_, err = service.UpdateAccount(ctx, biz.Actor{ID: repo.value.Account.ID, Admin: true}, UpdateAccountCommand{ID: repo.value.Account.ID, Admin: &revoke})
	requireIdentityError(t, err, biz.CodeConflict)
	_, err = service.UpdateAccount(ctx, biz.Actor{ID: 20, Admin: true}, UpdateAccountCommand{ID: repo.value.Account.ID})
	requireIdentityError(t, err, biz.CodeInvalid)
	if repo.stored != 0 || passwords.hashes != 0 || repo.value.Account.Admin {
		t.Fatal("rejected authority change wrote credentials", repo)
	}
}

func TestOnlyUsableAccountsMayBeGrantedAdministratorStatus(t *testing.T) {
	ctx := context.Background()
	grant, revoke, disabled := true, false, true
	for _, test := range []struct {
		name  string
		alter func(*Credentials)
	}{
		{"disabled", func(value *Credentials) { value.Account.Disabled = true }},
		{"placeholder", func(value *Credentials) { value.Account.Disabled, value.Account.IsPlaceholder = true, true }},
		{"needs reset", func(value *Credentials) { value.NeedsReset = true }},
		{"unsupported credentials", func(value *Credentials) { value.Scheme = "unknown" }},
	} {
		t.Run(test.name, func(t *testing.T) {
			service, repo, passwords := identitySubject(t)
			test.alter(&repo.value)
			original := repo.value
			_, err := service.UpdateAccount(ctx, biz.Actor{ID: 20, Admin: true}, UpdateAccountCommand{ID: original.Account.ID, Admin: &grant})
			requireIdentityError(t, err, biz.CodeInvalid)
			if repo.stored != 0 || repo.value != original || passwords.hashes != 0 {
				t.Fatal("unusable account acquired authority", repo)
			}
			// Revocation remains available even if the target can no longer sign in.
			repo.value.Account.Admin = true
			if account, err := service.UpdateAccount(ctx, biz.Actor{ID: 20, Admin: true}, UpdateAccountCommand{ID: original.Account.ID, Admin: &revoke}); err != nil || account.Admin {
				t.Fatal("unusable account could not lose administrator status", account, err)
			}
		})
	}
	service, repo, _ := identitySubject(t)
	_, err := service.UpdateAccount(ctx, biz.Actor{ID: 20, Admin: true}, UpdateAccountCommand{ID: repo.value.Account.ID, Admin: &grant, Disabled: &disabled})
	requireIdentityError(t, err, biz.CodeInvalid)
	if repo.stored != 0 || repo.value.Account.Disabled || repo.value.Account.Admin {
		t.Fatal("simultaneous grant and disable changed the account", repo)
	}
}
func TestProfileAndPasswordChangesRequireTheCurrentCredential(t *testing.T) {
	s, f, _ := identitySubject(t)
	actor := biz.Actor{ID: int64(1544389240)}
	email := " New@Example.com "
	_, err := s.EditProfile(context.Background(), actor, ProfileCommand{Email: &email, CurrentPassword: "wrong"})
	requireIdentityError(t, err, biz.CodeInvalid)
	var failure *biz.Error
	if !errors.As(err, &failure) || failure.Reason != biz.ReasonCurrentPasswordIncorrect {
		t.Fatal("profile credential rejection lacks a stable public reason", err)
	}
	err = s.ChangePassword(context.Background(), actor, PasswordCommand{CurrentPassword: "wrong", Password: "new-password-123"})
	requireIdentityError(t, err, biz.CodeInvalid)
	if !errors.As(err, &failure) || failure.Reason != biz.ReasonCurrentPasswordIncorrect {
		t.Fatal("password change rejection lacks a stable public reason", err)
	}
	if f.stored != 0 || f.value.Account.Email != "editor@example.com" || f.value.Hash != "hash:old-password-123" {
		t.Fatal("invalid current password mutated an account")
	}
	name := " Edited Name "
	account, err := s.EditProfile(context.Background(), actor, ProfileCommand{Name: &name, Email: &email, CurrentPassword: "old-password-123"})
	if err != nil || account.Name != "Edited Name" || account.Email != "new@example.com" {
		t.Fatalf("profile normalization failed: %+v %v", account, err)
	}
	err = s.ChangePassword(context.Background(), actor, PasswordCommand{CurrentPassword: "old-password-123", Password: "new-password-123"})
	if err != nil || f.value.Hash != "hash:new-password-123" {
		t.Fatal("password replacement failed")
	}
	if _, err := NewIdentityService(nil, &passwordFixture{}, sessionFixture{}); err == nil {
		t.Fatal("missing dependency accepted")
	}
}
