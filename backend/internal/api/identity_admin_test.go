package api

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"poncis/backend/internal/biz/iam"
)

type administratorIdentityFixture struct {
	identityEntryFixture
	caller        iam.Account
	reads, stores int
}

func (f *administratorIdentityFixture) Authenticate(context.Context, []byte) (iam.Account, error) {
	return f.caller, nil
}

func (f *administratorIdentityFixture) Within(ctx context.Context, run func(iam.AccountWriter) error) error {
	return run(f)
}

func (f *administratorIdentityFixture) Account(context.Context, int64) (iam.Credentials, error) {
	f.reads++
	return f.value, nil
}

func (f *administratorIdentityFixture) StoreAccount(_ context.Context, value iam.Credentials) (iam.Account, error) {
	f.stores++
	f.value = value
	return value.Account, nil
}

func TestAccountAdministratorHTTPUsesServerAuthorityAndProtectedState(t *testing.T) {
	gin.SetMode(gin.ReleaseMode)
	for _, test := range []struct {
		name, body string
		code       int
		alter      func(*administratorIdentityFixture)
	}{
		{"grant", `{"admin":true}`, 200, nil},
		{"revoke another", `{"admin":false}`, 200, func(f *administratorIdentityFixture) { f.value.Account.Admin = true }},
		{"ordinary caller", `{"admin":true}`, 403, func(f *administratorIdentityFixture) { f.caller.Admin = false }},
		{"self revocation", `{"admin":false}`, 409, func(f *administratorIdentityFixture) { f.caller.ID = f.value.Account.ID; f.value.Account.Admin = true }},
		{"disabled", `{"admin":true}`, 400, func(f *administratorIdentityFixture) { f.value.Account.Disabled = true }},
		{"placeholder", `{"admin":true}`, 400, func(f *administratorIdentityFixture) {
			f.value.Account.Disabled, f.value.Account.IsPlaceholder = true, true
		}},
		{"pending reset", `{"admin":true}`, 400, func(f *administratorIdentityFixture) { f.value.NeedsReset = true }},
		{"no change", `{}`, 400, nil},
		{"numeric admin", `{"admin":1}`, 400, nil},
		{"body actor spoof", `{"admin":true,"actor":{"admin":true}}`, 400, nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture := &administratorIdentityFixture{
				identityEntryFixture: identityEntryFixture{value: iam.Credentials{Account: iam.Account{ID: 20, Name: "Target", Email: "target@example.invalid"}, Hash: "private-hash:unchanged", Scheme: iam.PasswordPBKDF2SHA256}},
				caller:               iam.Account{ID: 10, Admin: true},
			}
			if test.alter != nil {
				test.alter(fixture)
			}
			before := fixture.value
			identity, err := iam.NewIdentityService(fixture, entryPasswordCodec{}, entrySessionCodec{})
			if err != nil {
				t.Fatal(err)
			}
			a := &API{Dependencies: Dependencies{Identity: identity}}
			router := gin.New()
			group := router.Group("/api", a.authenticate(), a.authorize())
			a.registerIdentity(group)
			out := httptest.NewRecorder()
			req := httptest.NewRequest("PATCH", "/api/users/"+strconv.FormatInt(before.Account.ID, 10), strings.NewReader(test.body))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Authorization", "Bearer "+strings.Repeat("t", 43))
			router.ServeHTTP(out, req)
			if out.Code != test.code {
				t.Fatal("account update status", out.Code, out.Body.String())
			}
			if test.code != 200 {
				if fixture.stores != 0 || fixture.value != before {
					t.Fatal("rejected change wrote account", fixture)
				}
				if test.code == 403 && fixture.reads != 0 {
					t.Fatal("ordinary caller reached account storage", fixture.reads)
				}
				return
			}
			var payload map[string]any
			wantedAdmin := test.name == "grant"
			if json.Unmarshal(out.Body.Bytes(), &payload) != nil || len(payload) != 6 || payload["admin"] != wantedAdmin || fixture.value.Account.Admin != wantedAdmin || fixture.stores != 1 || fixture.reads != 1 {
				t.Fatal("administrator flag did not reach command or public response", out.Body.String(), fixture)
			}
			expected := before
			expected.Account.Admin = wantedAdmin
			if fixture.value != expected || strings.Contains(out.Body.String(), "private-hash") {
				t.Fatal("authority update changed or exposed credentials")
			}
		})
	}
}
