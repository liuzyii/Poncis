//go:build api

package api_test

import (
	"net/http"
	"testing"
	"time"

	testkit "poncis/backend/test"
)

func TestAPIAccountIsolation(t *testing.T) {
	accounts := testkit.Accounts(t)
	client := testkit.SessionAs(t, accounts[1]) // Fixture identity with no team/project membership.

	var teams []map[string]any
	client.JSON(t, http.MethodGet, "/api/teams", nil, http.StatusOK, &teams)
	if len(teams) != 0 {
		t.Fatalf("unaffiliated account saw teams: %v", teams)
	}

	var projects []map[string]any
	client.JSON(t, http.MethodGet, "/api/projects", nil, http.StatusOK, &projects)
	if len(projects) != 0 {
		t.Fatalf("unaffiliated account saw projects: %v", projects)
	}

	var works []map[string]any
	client.JSON(t, http.MethodGet, "/api/project-sets", nil, http.StatusOK, &works)
	if len(works) != 0 {
		t.Fatalf("unaffiliated account saw project sets: %v", works)
	}

	// Resolve an existing target through the authorized user's public API so a
	// missing fixture cannot make a permission check appear to pass.
	owner := testkit.SessionAs(t, accounts[0])
	var visible []struct {
		ID string `json:"id"`
	}
	owner.JSON(t, http.MethodGet, "/api/projects?limit=1", nil, http.StatusOK, &visible)
	if len(visible) == 0 || visible[0].ID == "" {
		t.Fatal("primary account requires a visible project for permission isolation")
	}
	path := "/api/projects/" + visible[0].ID
	owner.Must(t, http.MethodGet, path, nil, http.StatusOK)
	for _, endpoint := range []string{path, path + "/pages", path + "/progress", path + "/exports"} {
		client.Must(t, http.MethodGet, endpoint, nil, http.StatusForbidden)
	}
	// Authorization must reject the request before interpreting the update.
	client.Must(t, http.MethodPatch, path, map[string]any{}, http.StatusForbidden)
}

func TestAPIAccountLifecycle(t *testing.T) {
	admin := testkit.Session(t)
	if admin.Map(t, http.MethodGet, "/api/me", nil, http.StatusOK)["admin"] != true {
		t.Fatal("account lifecycle requires the primary development account to be a site administrator")
	}
	suffix := time.Now().Format("20060102-150405.000000000")
	account := testkit.Account{
		Name: "api-e2e-account-" + suffix, Email: "api-e2e-" + suffix + "@poncis.invalid", Password: "E2E-start-2026",
	}
	create := map[string]any{"name": account.Name, "email": account.Email, "password": account.Password}
	created := admin.Map(t, http.MethodPost, "/api/users", create, http.StatusCreated)
	id, ok := created["id"].(string)
	if !ok || id == "" {
		t.Fatal("created account requires an identifier")
	}
	path := "/api/users/" + id
	t.Cleanup(func() {
		// Accounts have no delete API. Keep only this journey's account disabled;
		// the four development identities and their credentials remain untouched.
		updated := admin.Map(t, http.MethodPatch, path, map[string]any{"disabled": true}, http.StatusOK)
		if updated["disabled"] != true {
			t.Error("test account must remain disabled after the journey")
		}
	})
	admin.Must(t, http.MethodPost, "/api/users", create, http.StatusConflict)

	first := testkit.SessionAs(t, account)
	second := testkit.SessionAs(t, account)
	first.Must(t, http.MethodPatch, path, map[string]any{"admin": true}, http.StatusForbidden)
	first.Must(t, http.MethodGet, "/api/users", nil, http.StatusForbidden)

	if !t.Run("password change revokes all existing sessions", func(t *testing.T) {
		first.Must(t, http.MethodPost, "/api/me/password", map[string]any{
			"current_password": "wrong-current", "password": "E2E-next-2026",
		}, http.StatusBadRequest)
		first.Must(t, http.MethodGet, "/api/me", nil, http.StatusOK)
		second.Must(t, http.MethodGet, "/api/me", nil, http.StatusOK)
		first.Must(t, http.MethodPost, "/api/me/password", map[string]any{
			"current_password": account.Password, "password": "E2E-next-2026",
		}, http.StatusNoContent)
		first.Must(t, http.MethodGet, "/api/me", nil, http.StatusUnauthorized)
		second.Must(t, http.MethodGet, "/api/me", nil, http.StatusUnauthorized)
		testkit.New(t).Must(t, http.MethodPost, "/api/auth/login", map[string]any{
			"email": account.Email, "password": account.Password,
		}, http.StatusUnauthorized)
	}) {
		return
	}
	account.Password = "E2E-next-2026"
	renewed := testkit.SessionAs(t, account)
	if !t.Run("disabling the account revokes its renewed session", func(t *testing.T) {
		updated := admin.Map(t, http.MethodPatch, path, map[string]any{"disabled": true}, http.StatusOK)
		if updated["disabled"] != true {
			t.Fatal("administrator did not disable the test account")
		}
		renewed.Must(t, http.MethodGet, "/api/me", nil, http.StatusUnauthorized)
		testkit.New(t).Must(t, http.MethodPost, "/api/auth/login", map[string]any{
			"email": account.Email, "password": account.Password,
		}, http.StatusUnauthorized)
	}) {
		return
	}
	t.Run("re-enabling permits a fresh login without reviving old sessions", func(t *testing.T) {
		updated := admin.Map(t, http.MethodPatch, path, map[string]any{"disabled": false}, http.StatusOK)
		if updated["disabled"] != false {
			t.Fatal("administrator did not re-enable the test account")
		}
		first.Must(t, http.MethodGet, "/api/me", nil, http.StatusUnauthorized)
		second.Must(t, http.MethodGet, "/api/me", nil, http.StatusUnauthorized)
		renewed.Must(t, http.MethodGet, "/api/me", nil, http.StatusUnauthorized)
		fresh := testkit.SessionAs(t, account).Map(t, http.MethodGet, "/api/me", nil, http.StatusOK)
		if fresh["id"] != id || fresh["email"] != account.Email || fresh["admin"] != false || fresh["disabled"] != false {
			t.Fatalf("re-enabled account identity or permissions changed: %v", fresh)
		}
	})
}
