package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"golang.org/x/time/rate"

	"poncis/backend/internal/biz"
	biziam "poncis/backend/internal/biz/iam"
)

type identityEntryFixture struct {
	value   biziam.Credentials
	created int
}

func (f *identityEntryFixture) Credentials(context.Context, string) (biziam.Credentials, error) {
	return f.value, nil
}
func (f *identityEntryFixture) IssueSession(context.Context, biziam.Credentials, biziam.Session) (biziam.Account, error) {
	return f.value.Account, nil
}
func (f *identityEntryFixture) Authenticate(context.Context, []byte) (biziam.Account, error) {
	return f.value.Account, nil
}
func (f *identityEntryFixture) EndSession(context.Context, []byte) error { return nil }
func (f *identityEntryFixture) CreateAccount(context.Context, biziam.NewAccount) (biziam.Account, error) {
	f.created++
	return f.value.Account, nil
}
func (f *identityEntryFixture) Accounts(context.Context, biz.Page) ([]biziam.Account, error) {
	return []biziam.Account{f.value.Account}, nil
}
func (f *identityEntryFixture) Within(ctx context.Context, command func(biziam.AccountWriter) error) error {
	return command(f)
}
func (f *identityEntryFixture) Account(context.Context, int64) (biziam.Credentials, error) {
	return f.value, nil
}
func (f *identityEntryFixture) StoreAccount(_ context.Context, value biziam.Credentials) (biziam.Account, error) {
	f.value = value
	return value.Account, nil
}

type entryPasswordCodec struct{}

func (entryPasswordCodec) Hash(password string) (string, error) {
	return "private-hash:" + password, nil
}
func (entryPasswordCodec) Matches(hash string, password string) bool {
	return hash == "private-hash:"+password
}

type entrySessionCodec struct{}

func (entrySessionCodec) Mint() (string, []byte, error) {
	return strings.Repeat("t", 43), []byte("private-token-digest"), nil
}
func (entrySessionCodec) Digest(string) []byte { return []byte("private-token-digest") }

func TestIdentityHTTPKeepsPublicFieldsAndTrustedAccountIdentity(t *testing.T) {
	gin.SetMode(gin.ReleaseMode)
	fixture := &identityEntryFixture{value: biziam.Credentials{Account: biziam.Account{ID: 2440836320, Name: "Account", Email: "account@example.com"}, Hash: "private-hash:old-password-123", Scheme: biziam.PasswordPBKDF2SHA256}}
	identity, err := biziam.NewIdentityService(fixture, entryPasswordCodec{}, entrySessionCodec{})
	if err != nil {
		t.Fatal(err)
	}
	a := &API{Dependencies: Dependencies{Identity: identity}, Config: Config{PublicURL: "https://poncis.example"}, loginLimiter: rate.NewLimiter(20, 40), loginSlots: make(chan struct{}, 8)}
	router := gin.New()
	router.Use(a.security())
	router.POST("/api/auth/login", a.respond(200, a.login))
	group := router.Group("/api", a.authenticate(), a.authorize())
	a.registerIdentity(group)
	request := func(method string, path string, body string, authenticated bool) *httptest.ResponseRecorder {
		t.Helper()
		recorder := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if authenticated {
			req.Header.Set("Authorization", "Bearer "+strings.Repeat("t", 43))
		}
		router.ServeHTTP(recorder, req)
		return recorder
	}
	login := request(http.MethodPost, "/api/auth/login", `{"email":"account@example.com","password":"old-password-123"}`, false)
	if login.Code != 200 {
		t.Fatalf("login: %d %s", login.Code, login.Body.String())
	}
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(login.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if len(payload) != 3 || payload["user"] == nil || payload["token"] == nil || payload["expires_at"] == nil {
		t.Fatal("login response protocol changed")
	}
	var user map[string]any
	if err := json.Unmarshal(payload["user"], &user); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"id", "name", "email", "disabled", "admin", "is_placeholder"} {
		if _, ok := user[field]; !ok {
			t.Fatalf("missing public account field %s", field)
		}
	}
	if len(user) != 6 || strings.Contains(login.Body.String(), "private-hash") || strings.Contains(login.Body.String(), "private-token-digest") {
		t.Fatal("login leaked stored credentials or extra account fields")
	}
	cookies := login.Result().Cookies()
	if len(cookies) != 1 || !cookies[0].HttpOnly || !cookies[0].Secure || cookies[0].SameSite != http.SameSiteStrictMode || cookies[0].Name != "poncis_session" {
		t.Fatal("session cookie attributes changed")
	}
	create := request(http.MethodPost, "/api/users", `{"name":"Escalation","email":"new@example.com","password":"long-password-123","admin":true}`, true)
	if create.Code != 403 || fixture.created != 0 {
		t.Fatal("request body created administrator authority")
	}
	edit := request(http.MethodPatch, "/api/me", `{"name":"Updated"}`, true)
	if edit.Code != 200 || fixture.value.Account.Name != "Updated" || strings.Contains(edit.Body.String(), "private-hash") {
		t.Fatalf("profile route did not use new service: %d %s", edit.Code, edit.Body.String())
	}
	change := request(http.MethodPost, "/api/me/password", `{"current_password":"old-password-123","password":"replacement-pass"}`, true)
	if change.Code != 204 || change.Body.Len() != 0 || fixture.value.Hash != "private-hash:replacement-pass" {
		t.Fatal("password endpoint response or command changed")
	}
	bad := request(http.MethodPatch, "/api/me", `{"name":"Injected","admin":true}`, true)
	if bad.Code != 400 {
		t.Fatal("profile accepted an undeclared privilege field")
	}
}
