//go:build api

package api_test

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	testkit "poncis/backend/test"
)

type workspace struct{ teamID, workID, projectID string }

// Each writing journey owns its workspace. Imported content is never changed.
// The API has no workspace deletion operation; its test project is archived.
func newWorkspace(t *testing.T, client *testkit.Client) workspace {
	t.Helper()
	name := fmt.Sprintf("api-e2e-%d", time.Now().UnixNano())
	team := client.Map(t, http.MethodPost, "/api/teams", map[string]any{"name": name}, http.StatusCreated)
	if team["join_policy"] != "approval" {
		t.Fatalf("new teams must require approval: %v", team)
	}
	teamID := responseID(t, team)
	work := client.Map(t, http.MethodPost, "/api/project-sets", map[string]any{
		"team_id": teamID, "name": name, "source_language": "ja", "target_language": "zh-CN",
	}, http.StatusCreated)
	workID := responseID(t, work)
	chapter := client.Map(t, http.MethodPost, "/api/projects", map[string]any{
		"project_set_id": workID, "name": name,
	}, http.StatusCreated)
	w := workspace{teamID, workID, responseID(t, chapter)}
	t.Cleanup(func() {
		details := client.Map(t, http.MethodGet, "/api/projects/"+w.projectID, nil, http.StatusOK)
		current := details["project"].(map[string]any)
		if current["status"] != "archived" {
			client.Must(t, http.MethodPatch, "/api/projects/"+w.projectID, map[string]any{
				"status": "archived", "expected_version": current["version"],
			}, http.StatusOK)
		}
	})
	return w
}

func responseID(t *testing.T, value map[string]any) string {
	t.Helper()
	id, ok := value["id"].(string)
	if !ok || id == "" {
		t.Fatalf("response has no resource identity: %v", value)
	}
	return id
}

func TestAPIWorkspaceLifecycle(t *testing.T) {
	client := testkit.Session(t)
	w := newWorkspace(t, client)

	if !t.Run("settings use current versions and inherit work languages", func(t *testing.T) {
		team := client.Map(t, http.MethodGet, "/api/teams/"+w.teamID, nil, http.StatusOK)
		changed := client.Map(t, http.MethodPatch, "/api/teams/"+w.teamID, map[string]any{
			"description": "updated by workspace journey", "expected_version": team["version"],
		}, http.StatusOK)
		client.Must(t, http.MethodPatch, "/api/teams/"+w.teamID, map[string]any{
			"description": "stale write", "expected_version": team["version"],
		}, http.StatusConflict)
		if changed["description"] != "updated by workspace journey" || changed["version"] == team["version"] {
			t.Fatalf("team update was not versioned: %v", changed)
		}
		work := client.Map(t, http.MethodGet, "/api/project-sets/"+w.workID, nil, http.StatusOK)["project_set"].(map[string]any)
		updated := client.Map(t, http.MethodPatch, "/api/project-sets/"+w.workID, map[string]any{
			"name": work["name"], "description": "inherited metadata", "expected_version": work["version"],
		}, http.StatusOK)
		chapter := client.Map(t, http.MethodGet, "/api/projects/"+w.projectID, nil, http.StatusOK)["project"].(map[string]any)
		if chapter["team_id"] != w.teamID || chapter["project_set_id"] != w.workID || chapter["source_language"] != "ja" || chapter["target_language"] != "zh-CN" {
			t.Fatalf("chapter did not inherit its work: %v", chapter)
		}
		client.Must(t, http.MethodPatch, "/api/project-sets/"+w.workID, map[string]any{
			"name": "stale", "expected_version": work["version"],
		}, http.StatusConflict)
		if updated["version"] == work["version"] {
			t.Fatal("work version did not advance")
		}
	}) {
		return
	}

	t.Run("archiving blocks writes and reopening restores them", func(t *testing.T) {
		chapter := client.Map(t, http.MethodGet, "/api/projects/"+w.projectID, nil, http.StatusOK)["project"].(map[string]any)
		archived := client.Map(t, http.MethodPatch, "/api/projects/"+w.projectID, map[string]any{
			"status": "archived", "expected_version": chapter["version"],
		}, http.StatusOK)
		client.Must(t, http.MethodPost, "/api/projects/"+w.projectID+"/pages", map[string]any{"name": "blocked", "kind": "text"}, http.StatusConflict)
		client.Must(t, http.MethodPatch, "/api/projects/"+w.projectID, map[string]any{
			"status": "active", "expected_version": chapter["version"],
		}, http.StatusConflict)
		client.Must(t, http.MethodPatch, "/api/projects/"+w.projectID, map[string]any{
			"status": "active", "expected_version": archived["version"],
		}, http.StatusOK)
		page := client.Map(t, http.MethodPost, "/api/projects/"+w.projectID+"/pages", map[string]any{"name": "reopened", "kind": "text"}, http.StatusCreated)
		pageID := responseID(t, page)
		t.Cleanup(func() { client.Must(t, http.MethodDelete, "/api/pages/"+pageID, nil, http.StatusNoContent) })
		work := client.Map(t, http.MethodGet, "/api/project-sets/"+w.workID, nil, http.StatusOK)["project_set"].(map[string]any)
		client.Must(t, http.MethodPatch, "/api/project-sets/"+w.workID, map[string]any{
			"name": work["name"], "target_language": "en", "expected_version": work["version"],
		}, http.StatusBadRequest)
	})
}
