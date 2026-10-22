//go:build api

package api_test

import (
	"context"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	testkit "poncis/backend/test"
)

func TestAPIMembershipJourney(t *testing.T) {
	owner := testkit.Session(t)
	member := testkit.SessionAs(t, testkit.Accounts(t)[1])
	w := newWorkspace(t, owner)
	userID := responseID(t, member.Map(t, http.MethodGet, "/api/me", nil, http.StatusOK))
	var roles []struct {
		ID           string
		TemplateCode string `json:"template_code"`
	}
	owner.JSON(t, http.MethodGet, "/api/teams/"+w.teamID+"/roles", nil, http.StatusOK, &roles)
	roleIDs := map[string]string{}
	for _, role := range roles {
		roleIDs[role.TemplateCode] = role.ID
	}
	if roleIDs["reader"] == "" || roleIDs["translator"] == "" {
		t.Fatal("team roles are missing")
	}
	t.Cleanup(func() {
		var requests []map[string]any
		owner.JSON(t, http.MethodGet, "/api/teams/"+w.teamID+"/membership-requests", nil, http.StatusOK, &requests)
		for _, request := range requests {
			if request["user_id"] == userID && request["status"] == "pending" {
				decision := "reject"
				if request["kind"] == "invitation" {
					decision = "withdraw"
				}
				owner.Must(t, http.MethodPost, "/api/membership-requests/"+responseID(t, request)+"/decision", map[string]any{
					"decision": decision, "expected_version": request["version"],
				}, http.StatusOK)
			}
		}
		var members []struct {
			UserID  string `json:"user_id"`
			RoleID  string `json:"role_id"`
			Active  bool
			Version int64
		}
		owner.JSON(t, http.MethodGet, "/api/teams/"+w.teamID+"/members", nil, http.StatusOK, &members)
		for _, value := range members {
			if value.UserID == userID && value.Active {
				owner.Must(t, http.MethodPut, "/api/teams/"+w.teamID+"/members", map[string]any{
					"user_id": userID, "role_id": value.RoleID, "active": false, "expected_version": value.Version,
				}, http.StatusOK)
			}
		}
	})

	if !t.Run("approval cannot be self-approved or replayed", func(t *testing.T) {
		member.Must(t, http.MethodGet, "/api/projects/"+w.projectID, nil, http.StatusForbidden)
		result := member.Map(t, http.MethodPost, "/api/teams/"+w.teamID+"/applications", map[string]any{}, http.StatusCreated)
		if result["joined"] != false {
			t.Fatalf("approval joined immediately: %v", result)
		}
		request := result["request"].(map[string]any)
		path := "/api/membership-requests/" + responseID(t, request) + "/decision"
		body := map[string]any{"decision": "accept", "expected_version": request["version"]}
		member.Must(t, http.MethodPost, path, body, http.StatusConflict)
		accepted := owner.Map(t, http.MethodPost, path, body, http.StatusOK)
		if accepted["status"] != "accepted" {
			t.Fatalf("application was not accepted: %v", accepted)
		}
		owner.Must(t, http.MethodPost, path, body, http.StatusConflict)
		member.Must(t, http.MethodGet, "/api/projects/"+w.projectID, nil, http.StatusOK)
		receipt := owner.Map(t, http.MethodPost, "/api/project-sets/"+w.workID+"/extract-terms", map[string]any{}, http.StatusAccepted)
		groupID := receipt["group_id"].(string)
		t.Cleanup(func() { owner.Must(t, http.MethodDelete, "/api/tasks/"+groupID, nil, http.StatusNoContent) })
		group := member.Map(t, http.MethodGet, "/api/tasks/"+groupID, nil, http.StatusOK)["group"].(map[string]any)
		if group["can_delete"] != false {
			t.Fatal("reader can delete another user's task")
		}
		member.Must(t, http.MethodDelete, "/api/tasks/"+groupID, nil, http.StatusForbidden)
	}) {
		return
	}

	page := owner.Map(t, http.MethodPost, "/api/projects/"+w.projectID+"/pages", map[string]any{
		"name": "permission-journey", "kind": "text",
	}, http.StatusCreated)
	pageID := responseID(t, page)
	t.Cleanup(func() { owner.Must(t, http.MethodDelete, "/api/pages/"+pageID, nil, http.StatusNoContent) })

	if !t.Run("role changes affect the existing session immediately", func(t *testing.T) {
		access := member.Map(t, http.MethodGet, "/api/teams/"+w.teamID+"/access", nil, http.StatusOK)
		membership := access["membership"].(map[string]any)
		if membership["role_id"] != roleIDs["reader"] {
			t.Fatalf("self-initiated join was not a reader: %v", membership)
		}
		member.Must(t, http.MethodPost, "/api/pages/"+pageID+"/sources", map[string]any{"raw": "blocked"}, http.StatusForbidden)
		updated := owner.Map(t, http.MethodPut, "/api/teams/"+w.teamID+"/members", map[string]any{
			"user_id": userID, "role_id": roleIDs["translator"], "expected_version": membership["version"],
		}, http.StatusOK)
		owner.Must(t, http.MethodPut, "/api/teams/"+w.teamID+"/members", map[string]any{
			"user_id": userID, "role_id": roleIDs["reader"], "expected_version": membership["version"],
		}, http.StatusConflict)
		member.Must(t, http.MethodPost, "/api/pages/"+pageID+"/sources", map[string]any{"raw": "権限の確認"}, http.StatusCreated)
		owner.Must(t, http.MethodPut, "/api/teams/"+w.teamID+"/members", map[string]any{
			"user_id": userID, "role_id": roleIDs["reader"], "expected_version": updated["version"],
		}, http.StatusOK)
		member.Must(t, http.MethodPost, "/api/pages/"+pageID+"/sources", map[string]any{"raw": "revoked"}, http.StatusForbidden)
	}) {
		return
	}

	if !t.Run("leaving revokes HTTP and an already open event stream", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		conn, _, err := member.Dial(ctx, testkit.Query("/ws", "project_id", w.projectID))
		if err != nil {
			t.Fatal(err)
		}
		defer conn.CloseNow()
		received := make(chan map[string]any, 8)
		closed := make(chan error, 1)
		go func() {
			for {
				var event map[string]any
				if err := wsjson.Read(ctx, conn, &event); err != nil {
					closed <- err
					return
				}
				select {
				case received <- event:
				case <-ctx.Done():
					return
				}
			}
		}()
		// Reading concurrently lets Ping confirm that the server processes the socket.
		if err := conn.Ping(ctx); err != nil {
			t.Fatal(err)
		}
		owner.Must(t, http.MethodPatch, "/api/pages/"+pageID, map[string]any{"display_name": "event-visible"}, http.StatusOK)
		select {
		case event := <-received:
			if event["project_id"] != w.projectID || event["object_id"] != pageID || event["kind"] != "page" {
				t.Fatalf("wrong project event: %v", event)
			}
		case err := <-closed:
			t.Fatalf("reader stream closed before revocation: %v", err)
		case <-ctx.Done():
			t.Fatal("saved edit did not reach the reader")
		}
		membership := member.Map(t, http.MethodGet, "/api/teams/"+w.teamID+"/access", nil, http.StatusOK)["membership"].(map[string]any)
		member.Must(t, http.MethodPost, "/api/teams/"+w.teamID+"/leave", map[string]any{"expected_version": membership["version"]}, http.StatusNoContent)
		member.Must(t, http.MethodGet, "/api/projects/"+w.projectID, nil, http.StatusForbidden)
		owner.Must(t, http.MethodPatch, "/api/pages/"+pageID, map[string]any{"display_name": "event-private"}, http.StatusOK)
		select {
		case err := <-closed:
			if websocket.CloseStatus(err) != websocket.StatusPolicyViolation {
				t.Fatalf("revoked socket closed with %v", err)
			}
		case event := <-received:
			t.Fatalf("revoked reader received an event: %v", event)
		case <-ctx.Done():
			t.Fatal("revoked stream remained open")
		}
	}) {
		return
	}

	t.Run("open joins as reader and closed denies applications", func(t *testing.T) {
		team := owner.Map(t, http.MethodGet, "/api/teams/"+w.teamID, nil, http.StatusOK)
		team = owner.Map(t, http.MethodPatch, "/api/teams/"+w.teamID, map[string]any{
			"join_policy": "open", "expected_version": team["version"],
		}, http.StatusOK)
		result := member.Map(t, http.MethodPost, "/api/teams/"+w.teamID+"/applications", map[string]any{}, http.StatusCreated)
		if result["joined"] != true || result["request"] != nil {
			t.Fatalf("open join was not immediate: %v", result)
		}
		access := member.Map(t, http.MethodGet, "/api/teams/"+w.teamID+"/access", nil, http.StatusOK)
		membership := access["membership"].(map[string]any)
		if membership["role_id"] != roleIDs["reader"] {
			t.Fatalf("open join granted a higher role: %v", membership)
		}
		member.Must(t, http.MethodPost, "/api/teams/"+w.teamID+"/leave", map[string]any{"expected_version": membership["version"]}, http.StatusNoContent)
		owner.Must(t, http.MethodPatch, "/api/teams/"+w.teamID, map[string]any{
			"join_policy": "closed", "expected_version": team["version"],
		}, http.StatusOK)
		member.Must(t, http.MethodPost, "/api/teams/"+w.teamID+"/applications", map[string]any{}, http.StatusConflict)
		var visible []map[string]any
		member.JSON(t, http.MethodGet, "/api/teams", nil, http.StatusOK, &visible)
		if slices.ContainsFunc(visible, func(value map[string]any) bool { return value["id"] == w.teamID }) {
			t.Fatal("left team remained in the member's workspace")
		}
	})

	t.Run("closed teams still accept explicit invitations only from their recipient", func(t *testing.T) {
		invitation := owner.Map(t, http.MethodPost, "/api/teams/"+w.teamID+"/invitations", map[string]any{
			"account": testkit.Accounts(t)[1].Email, "role_id": roleIDs["translator"],
		}, http.StatusCreated)
		id := responseID(t, invitation)
		var inbox []map[string]any
		member.JSON(t, http.MethodGet, testkit.Query("/api/me/membership-requests", "limit", "500"), nil, http.StatusOK, &inbox)
		if !slices.ContainsFunc(inbox, func(value map[string]any) bool { return value["id"] == id && value["status"] == "pending" }) {
			t.Fatal("recipient cannot see the pending invitation")
		}
		path := "/api/membership-requests/" + id + "/decision"
		body := map[string]any{"decision": "accept", "expected_version": invitation["version"]}
		owner.Must(t, http.MethodPost, path, body, http.StatusForbidden)
		member.Must(t, http.MethodPost, path, body, http.StatusOK)
		member.Must(t, http.MethodPost, path, body, http.StatusConflict)
		membership := member.Map(t, http.MethodGet, "/api/teams/"+w.teamID+"/access", nil, http.StatusOK)["membership"].(map[string]any)
		if membership["role_id"] != roleIDs["translator"] {
			t.Fatal("invitation lost its explicit role")
		}
		member.Must(t, http.MethodPost, "/api/teams/"+w.teamID+"/leave", map[string]any{"expected_version": membership["version"]}, http.StatusNoContent)
	})
}
