//go:build api

package api_test

import (
	"net/http"
	"testing"
	"time"

	testkit "poncis/backend/test"
)

// Empty chapters are a real, synchronous task path: no model or storage double
// is needed to verify frozen membership, scope filters, controls and deletion.
func TestAPITaskManagement(t *testing.T) {
	client := testkit.Session(t)
	w := newWorkspace(t, client)
	second := client.Map(t, http.MethodPost, "/api/projects", map[string]any{
		"project_set_id": w.workID, "name": "second empty chapter",
	}, http.StatusCreated)
	secondID := responseID(t, second)
	t.Cleanup(func() {
		chapter := client.Map(t, http.MethodGet, "/api/projects/"+secondID, nil, http.StatusOK)["project"].(map[string]any)
		client.Must(t, http.MethodPatch, "/api/projects/"+secondID, map[string]any{
			"status": "archived", "expected_version": chapter["version"],
		}, http.StatusOK)
	})
	receipt := client.Map(t, http.MethodPost, "/api/project-sets/"+w.workID+"/extract-terms", map[string]any{
		"project_ids": []string{w.projectID, secondID},
	}, http.StatusAccepted)
	groupID, ok := receipt["group_id"].(string)
	if !ok || groupID == "" {
		t.Fatalf("no task group receipt: %v", receipt)
	}
	deleted := false
	t.Cleanup(func() {
		if !deleted {
			client.Must(t, http.MethodDelete, "/api/tasks/"+groupID, nil, http.StatusNoContent)
		}
	})

	var taskID string
	if !t.Run("all scopes expose the same committed group", func(t *testing.T) {
		for _, query := range []string{
			testkit.Query("/api/tasks", "team_id", w.teamID),
			testkit.Query("/api/tasks", "team_id", w.teamID, "project_set_id", w.workID),
			testkit.Query("/api/tasks", "team_id", w.teamID, "project_id", w.projectID),
		} {
			list := client.Map(t, http.MethodGet, query, nil, http.StatusOK)
			items := list["items"].([]any)
			if list["total"] != float64(1) || len(items) != 1 || items[0].(map[string]any)["id"] != groupID {
				t.Fatalf("task disappeared or scope broadened: %v", list)
			}
		}
		detail := client.Map(t, http.MethodGet, testkit.Query("/api/tasks/"+groupID, "limit", "1"), nil, http.StatusOK)
		group := detail["group"].(map[string]any)
		counts := group["counts"].(map[string]any)
		if group["scope"] != "project_set" || group["status"] != "succeeded" || counts["total"] != float64(2) || counts["succeeded"] != float64(2) ||
			group["storage_bytes"] != float64(0) || group["can_cancel"] != false || group["can_retry"] != false || group["can_delete"] != true {
			t.Fatalf("inconsistent terminal group: %v", group)
		}
		queued, err := time.Parse(time.RFC3339Nano, group["queued_at"].(string))
		if err != nil || queued.IsZero() {
			t.Fatalf("invalid queued timestamp: %v", group["queued_at"])
		}
		finished, err := time.Parse(time.RFC3339Nano, group["finished_at"].(string))
		if err != nil || finished.Before(queued) {
			t.Fatalf("invalid completion timestamp: %v", group["finished_at"])
		}
		first := detail["items"].([]any)[0].(map[string]any)
		taskID = first["task_id"].(string)
		if first["skipped_reason"] != "no_saved_original_text" || first["retry_count"] != float64(0) || first["available"] != false {
			t.Fatalf("empty chapter produced a result or lost its reason: %v", first)
		}
		cursor, ok := detail["next_cursor"].(string)
		if !ok || cursor == "" {
			t.Fatal("batch detail lost its continuation cursor")
		}
		next := client.Map(t, http.MethodGet, testkit.Query("/api/tasks/"+groupID, "limit", "1", "after", cursor), nil, http.StatusOK)
		more := next["items"].([]any)
		if len(more) != 1 || more[0].(map[string]any)["task_id"] == taskID {
			t.Fatalf("batch cursor repeated or omitted a task: %v", next)
		}
		typed := client.Map(t, http.MethodGet, "/api/term-tasks/"+taskID, nil, http.StatusOK)
		if typed["group_id"] != groupID || typed["status"] != "succeeded" || typed["result"] != nil {
			t.Fatalf("typed task disagrees with group: %v", typed)
		}
	}) {
		return
	}

	t.Run("filters narrow results without changing group membership", func(t *testing.T) {
		for _, filter := range [][2]string{{"kind", "terms"}, {"status", "succeeded"}} {
			list := client.Map(t, http.MethodGet, testkit.Query("/api/tasks", "team_id", w.teamID, filter[0], filter[1]), nil, http.StatusOK)
			if list["total"] != float64(1) || len(list["items"].([]any)) != 1 || list["items"].([]any)[0].(map[string]any)["id"] != groupID {
				t.Fatal("matching task filter lost the committed group", list)
			}
		}
		for _, filter := range [][2]string{{"kind", "analysis"}, {"kind", "prefill"}, {"kind", "export"}, {"status", "queued"}, {"status", "running"}, {"status", "failed"}, {"status", "cancelled"}} {
			list := client.Map(t, http.MethodGet, testkit.Query("/api/tasks", "team_id", w.teamID, filter[0], filter[1]), nil, http.StatusOK)
			if list["total"] != float64(0) || len(list["items"].([]any)) != 0 {
				t.Fatal("nonmatching task filter broadened the list", list)
			}
		}
		detail := client.Map(t, http.MethodGet, testkit.Query("/api/tasks/"+groupID, "status", "failed"), nil, http.StatusOK)
		if len(detail["items"].([]any)) != 0 || detail["group"].(map[string]any)["counts"].(map[string]any)["total"] != float64(2) {
			t.Fatal("detail filtering changed the frozen group or exposed nonmatching children", detail)
		}
		narrowed := client.Map(t, http.MethodGet, testkit.Query("/api/tasks/"+groupID, "project_id", secondID), nil, http.StatusOK)
		children := narrowed["items"].([]any)
		if len(children) != 1 || children[0].(map[string]any)["project_id"] != secondID || narrowed["group"].(map[string]any)["counts"].(map[string]any)["total"] != float64(2) {
			t.Fatal("project narrowing lost whole-group membership or exposed the other chapter", narrowed)
		}
	})

	t.Run("invalid filters and unrelated scopes cannot fall back to the full list", func(t *testing.T) {
		for _, invalid := range [][2]string{{"kind", "unknown"}, {"status", "pending"}, {"limit", "0"}, {"limit", "501"}, {"after", "bad-cursor"}, {"result", "available"}} {
			client.Must(t, http.MethodGet, testkit.Query("/api/tasks", "team_id", w.teamID, invalid[0], invalid[1]), nil, http.StatusBadRequest)
			client.Must(t, http.MethodGet, testkit.Query("/api/tasks/"+groupID, invalid[0], invalid[1]), nil, http.StatusBadRequest)
		}
		client.Must(t, http.MethodGet, "/api/tasks", nil, http.StatusBadRequest)
		other := newWorkspace(t, client)
		for _, path := range []string{
			testkit.Query("/api/tasks", "team_id", w.teamID, "project_set_id", other.workID),
			testkit.Query("/api/tasks", "team_id", w.teamID, "project_id", other.projectID),
			testkit.Query("/api/tasks/"+groupID, "team_id", other.teamID),
			testkit.Query("/api/tasks/"+groupID, "project_set_id", other.workID),
			testkit.Query("/api/tasks/"+groupID, "project_id", other.projectID),
		} {
			client.Must(t, http.MethodGet, path, nil, http.StatusForbidden)
		}
		for _, kind := range []string{"analysis", "prefill"} {
			client.Must(t, http.MethodGet, "/api/"+kind+"-tasks/"+taskID, nil, http.StatusNotFound)
		}
	})

	t.Run("task visibility follows live membership while controls stay with the initiator", func(t *testing.T) {
		anonymous := testkit.New(t)
		peer := testkit.SessionAs(t, testkit.Accounts(t)[1])
		for _, path := range []string{testkit.Query("/api/tasks", "team_id", w.teamID), "/api/tasks/" + groupID, "/api/term-tasks/" + taskID} {
			anonymous.Must(t, http.MethodGet, path, nil, http.StatusUnauthorized)
			peer.Must(t, http.MethodGet, path, nil, http.StatusForbidden)
		}
		peerID := responseID(t, peer.Map(t, http.MethodGet, "/api/me", nil, http.StatusOK))
		readerID := ""
		// Role templates use a snake_case field on the wire.
		var roleRows []map[string]any
		client.JSON(t, http.MethodGet, "/api/teams/"+w.teamID+"/roles", nil, http.StatusOK, &roleRows)
		for _, role := range roleRows {
			if role["template_code"] == "reader" {
				readerID = responseID(t, role)
			}
		}
		if readerID == "" {
			t.Fatal("reader role is missing")
		}
		membership := client.Map(t, http.MethodPut, "/api/teams/"+w.teamID+"/members", map[string]any{"user_id": peerID, "role_id": readerID, "expected_version": 0}, http.StatusOK)
		active := true
		t.Cleanup(func() {
			if active {
				client.Must(t, http.MethodPut, "/api/teams/"+w.teamID+"/members", map[string]any{"user_id": peerID, "role_id": readerID, "active": false, "expected_version": membership["version"]}, http.StatusOK)
			}
		})
		detail := peer.Map(t, http.MethodGet, "/api/tasks/"+groupID, nil, http.StatusOK)
		group := detail["group"].(map[string]any)
		if group["can_cancel"] != false || group["can_retry"] != false || group["can_delete"] != false {
			t.Fatal("a reader inherited the initiator's task controls", group)
		}
		typed := peer.Map(t, http.MethodGet, "/api/term-tasks/"+taskID, nil, http.StatusOK)
		if typed["status"] != "succeeded" || typed["result"] != nil {
			t.Fatal("readable task metadata leaked a result", typed)
		}
		for _, path := range []string{"/api/tasks/" + groupID + "/cancel", "/api/tasks/" + groupID + "/retry-failed", "/api/term-tasks/" + taskID + "/cancel", "/api/term-tasks/" + taskID + "/retry"} {
			peer.Must(t, http.MethodPost, path, map[string]any{}, http.StatusForbidden)
		}
		peer.Must(t, http.MethodDelete, "/api/tasks/"+groupID, nil, http.StatusForbidden)
		client.Must(t, http.MethodPut, "/api/teams/"+w.teamID+"/members", map[string]any{"user_id": peerID, "role_id": readerID, "active": false, "expected_version": membership["version"]}, http.StatusOK)
		active = false
		for _, path := range []string{testkit.Query("/api/tasks", "team_id", w.teamID), "/api/tasks/" + groupID, "/api/term-tasks/" + taskID} {
			peer.Must(t, http.MethodGet, path, nil, http.StatusForbidden)
		}
		after := client.Map(t, http.MethodGet, "/api/tasks/"+groupID, nil, http.StatusOK)["group"].(map[string]any)
		if after["status"] != "succeeded" || after["counts"].(map[string]any)["total"] != float64(2) || after["retry_count"] != float64(0) {
			t.Fatal("denied commands changed the task group", after)
		}
	})

	t.Run("invalid narrowing and terminal actions do not mutate the group", func(t *testing.T) {
		client.Must(t, http.MethodGet, testkit.Query("/api/tasks", "team_id", w.teamID, "page_id", "999999999"), nil, http.StatusNotFound)
		client.Must(t, http.MethodGet, testkit.Query("/api/tasks", "team_id", w.teamID, "project_set_id", "999999999"), nil, http.StatusNotFound)
		client.Must(t, http.MethodPost, "/api/tasks/"+groupID+"/cancel", map[string]any{}, http.StatusForbidden)
		client.Must(t, http.MethodPost, "/api/tasks/"+groupID+"/retry-failed", map[string]any{}, http.StatusForbidden)
		if taskID == "" {
			t.Fatal("task identity was not read")
		}
		client.Must(t, http.MethodPost, "/api/term-tasks/"+taskID+"/cancel", map[string]any{}, http.StatusConflict)
		client.Must(t, http.MethodPost, "/api/term-tasks/"+taskID+"/retry", map[string]any{}, http.StatusConflict)
		detail := client.Map(t, http.MethodGet, "/api/tasks/"+groupID, nil, http.StatusOK)
		if detail["group"].(map[string]any)["status"] != "succeeded" {
			t.Fatal("rejected action changed task state")
		}
	})

	t.Run("deleting a group also removes its typed tasks", func(t *testing.T) {
		client.Must(t, http.MethodDelete, "/api/tasks/"+groupID, nil, http.StatusNoContent)
		deleted = true
		client.Must(t, http.MethodGet, "/api/tasks/"+groupID, nil, http.StatusNotFound)
		client.Must(t, http.MethodGet, "/api/term-tasks/"+taskID, nil, http.StatusNotFound)
		list := client.Map(t, http.MethodGet, testkit.Query("/api/tasks", "team_id", w.teamID), nil, http.StatusOK)
		if list["total"] != float64(0) || len(list["items"].([]any)) != 0 {
			t.Fatalf("deleted group remained visible: %v", list)
		}
	})
}
