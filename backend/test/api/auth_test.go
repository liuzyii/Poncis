//go:build api

package api_test

import (
	"net/http"
	"testing"

	testkit "poncis/backend/test"
)

func TestAPIAuth(t *testing.T) {
	accounts := testkit.Accounts(t)
	t.Run("anonymous requests are rejected", func(t *testing.T) {
		client := testkit.New(t)
		status, body := client.Do(t, http.MethodGet, "/api/me", nil)
		if status != http.StatusUnauthorized {
			t.Fatalf("anonymous /api/me: %d %s", status, body)
		}
	})

	t.Run("failed login does not establish a session", func(t *testing.T) {
		client := testkit.New(t)
		client.Must(t, http.MethodPost, "/api/auth/login", map[string]any{
			"email": accounts[0].Email, "password": accounts[0].Password + "-invalid",
		}, http.StatusUnauthorized)
		client.Must(t, http.MethodGet, "/api/me", nil, http.StatusUnauthorized)
	})

	for _, identity := range accounts {
		t.Run("login "+identity.Name, func(t *testing.T) {
			client := testkit.SessionAs(t, identity)
			account := client.Map(t, http.MethodGet, "/api/me", nil, http.StatusOK)
			if account["email"] != identity.Email {
				t.Fatalf("login identity: %v", account)
			}
		})
	}

	t.Run("logout revokes one session and rejects replay", func(t *testing.T) {
		browser := testkit.SessionAs(t, accounts[0])
		otherBrowser := testkit.SessionAs(t, accounts[0])
		token := browser.SessionToken(t)

		// A foreign website cannot use the browser cookie to log its user out.
		browser.Must(t, http.MethodPost, "/api/auth/logout", nil, http.StatusForbidden,
			http.Header{"Origin": {"https://foreign.invalid"}})
		browser.Must(t, http.MethodGet, "/api/me", nil, http.StatusOK)
		browser.Must(t, http.MethodPost, "/api/auth/logout", nil, http.StatusNoContent)
		browser.Must(t, http.MethodGet, "/api/me", nil, http.StatusUnauthorized)
		testkit.New(t).Must(t, http.MethodGet, "/api/me", nil, http.StatusUnauthorized,
			http.Header{"Authorization": {"Bearer " + token}})
		otherBrowser.Must(t, http.MethodGet, "/api/me", nil, http.StatusOK)
	})
}
