//go:build api

package api_test

import (
	"math"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	testkit "poncis/backend/test"
)

func TestAPIAutomation(t *testing.T) {
	client := testkit.Session(t)

	t.Run("original extraction preserves a real image page until saving", func(t *testing.T) {
		// Fixed sample read from the development database: project 88, 01.jpg,
		// page 1894 with ten existing marked entries. No original is edited here.
		const projectID, pageID = "88", "1894"
		before := readEditingPage(t, client, pageID)
		if len(before) == 0 {
			t.Fatal("development image fixture has no existing entries")
		}
		project := client.Map(t, http.MethodGet, "/api/projects/"+projectID, nil, http.StatusOK)["project"].(map[string]any)
		type imageReceipt struct {
			ID, Status string
			Captured   []pageSource `json:"captured_sources"`
			Result     *struct {
				Items []struct {
					SourceID string `json:"source_id"`
					Content  string `json:"content"`
					X, Y     float64
				}
			}
		}
		var answer imageReceipt
		client.JSON(t, http.MethodPost, "/api/pages/"+pageID+"/analysis", map[string]any{"page_id": pageID, "mode": "text"}, http.StatusOK, &answer)
		if answer.ID == "" {
			t.Fatal("image extraction returned no task identity")
		}
		groups := client.Map(t, http.MethodGet, testkit.Query("/api/tasks", "team_id", project["team_id"].(string), "page_id", pageID, "kind", "analysis"), nil, http.StatusOK)["items"].([]any)
		groupID := ""
		for _, value := range groups {
			id := responseID(t, value.(map[string]any))
			detail := client.Map(t, http.MethodGet, "/api/tasks/"+id, nil, http.StatusOK)
			for _, item := range detail["items"].([]any) {
				if item.(map[string]any)["task_id"] == answer.ID {
					groupID = id
				}
			}
		}
		if groupID == "" {
			t.Fatal("image task was absent from its page task list")
		}
		t.Cleanup(func() {
			group := client.Map(t, http.MethodGet, "/api/tasks/"+groupID, nil, http.StatusOK)["group"].(map[string]any)
			if group["can_cancel"] == true {
				client.Do(t, http.MethodPost, "/api/tasks/"+groupID+"/cancel", map[string]any{})
			}
			client.Must(t, http.MethodDelete, "/api/tasks/"+groupID, nil, http.StatusNoContent)
		})
		deadline := time.NewTimer(3 * time.Minute)
		defer deadline.Stop()
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for answer.Status == "queued" || answer.Status == "running" {
			select {
			case <-deadline.C:
				t.Fatal("image extraction did not finish within three minutes")
			case <-ticker.C:
				client.JSON(t, http.MethodGet, "/api/analysis-tasks/"+answer.ID, nil, http.StatusOK, &answer)
			}
		}
		if answer.Status != "succeeded" || answer.Result == nil || len(answer.Captured) != len(before) {
			t.Fatalf("image extraction lost its saved entries or result: status=%s", answer.Status)
		}
		known := map[string]pageSource{}
		for _, source := range before {
			known[source.ID] = source
		}
		seen := map[string]bool{}
		for _, item := range answer.Result.Items {
			if strings.TrimSpace(item.Content) == "" {
				t.Fatal("image extraction returned an empty original")
			}
			for _, coordinate := range []float64{item.X, item.Y} {
				if coordinate < 0 || coordinate > 1 || math.Abs(coordinate*10000-math.Round(coordinate*10000)) > 1e-7 {
					t.Fatal("model coordinates violate the four-decimal contract")
				}
			}
			if item.SourceID != "" {
				source, exists := known[item.SourceID]
				if !exists || seen[item.SourceID] {
					t.Fatal("image extraction duplicated or invented an existing identity")
				}
				seen[item.SourceID] = true
				if (source.X != nil && item.X != *source.X) || (source.Y != nil && item.Y != *source.Y) {
					t.Fatal("image extraction moved an existing marker")
				}
			}
		}
		if len(seen) != len(before) {
			t.Fatal("image extraction omitted existing entry identities")
		}
		if !reflect.DeepEqual(readEditingPage(t, client, pageID), before) {
			t.Fatal("image extraction overwrote saved originals, translations or proofs")
		}
	})

	t.Run("admission boundaries", func(t *testing.T) {
		w := newWorkspace(t, client)
		analysis := client.Map(t, http.MethodPost, "/api/projects/"+w.projectID+"/analysis", map[string]any{"mode": "text"}, http.StatusAccepted)
		if ids, ok := analysis["task_ids"].([]any); !ok || len(ids) != 0 {
			t.Fatalf("empty project analysis: %v", analysis)
		}
		prefill := client.Map(t, http.MethodPost, "/api/projects/"+w.projectID+"/prefill", map[string]any{}, http.StatusAccepted)
		if ids, ok := prefill["task_ids"].([]any); !ok || len(ids) != 0 {
			t.Fatalf("empty project prefill: %v", prefill)
		}
		client.Must(t, http.MethodPost, "/api/projects/"+w.projectID+"/extract-terms", map[string]any{}, http.StatusBadRequest)
		base := client.Map(t, http.MethodGet, "/api/project-sets/"+w.workID+"/term-base", nil, http.StatusOK)
		client.Must(t, http.MethodPost, "/api/projects/"+w.projectID+"/extracted-terms/apply", map[string]any{"base_id": base["id"], "terms": []any{}}, http.StatusOK)
		pageID := createEditingPage(t, client, w.projectID)
		client.Must(t, http.MethodPost, "/api/pages/"+pageID+"/analysis", map[string]any{"page_id": pageID, "mode": "text"}, http.StatusBadRequest)
		empty := client.Map(t, http.MethodPost, "/api/pages/"+pageID+"/prefill", map[string]any{}, http.StatusOK)
		if ids, ok := empty["task_ids"].([]any); !ok || len(ids) != 0 {
			t.Fatalf("blank page was sent to a model: %v", empty)
		}
		for _, kind := range []string{"analysis", "prefill", "term"} {
			client.Must(t, http.MethodGet, "/api/"+kind+"-tasks/999999999", nil, http.StatusNotFound)
		}
	})

	t.Run("real model results remain private until ordinary saving", func(t *testing.T) {
		w := newWorkspace(t, client)
		pageID := createEditingPage(t, client, w.projectID)
		source := client.Map(t, http.MethodPost, "/api/pages/"+pageID+"/sources", map[string]any{"raw": "こんにちは"}, http.StatusCreated)
		sourceID := responseID(t, source)
		type receipt struct {
			ID         string
			Status     string
			QueuedAt   time.Time    `json:"queued_at"`
			StartedAt  *time.Time   `json:"started_at"`
			FinishedAt *time.Time   `json:"finished_at"`
			Captured   []pageSource `json:"captured_sources"`
			Result     *struct {
				Items []struct {
					SourceID    string `json:"source_id"`
					Translation string
				}
			}
		}
		var answer receipt
		client.JSON(t, http.MethodPost, "/api/pages/"+pageID+"/prefill", map[string]any{}, http.StatusOK, &answer)
		if answer.ID == "" {
			t.Fatal("no real task receipt")
		}
		groups := client.Map(t, http.MethodGet, testkit.Query("/api/tasks", "team_id", w.teamID), nil, http.StatusOK)["items"].([]any)
		if len(groups) != 1 {
			t.Fatalf("prefill did not create exactly one group: %v", groups)
		}
		groupID := responseID(t, groups[0].(map[string]any))
		t.Cleanup(func() {
			group := client.Map(t, http.MethodGet, "/api/tasks/"+groupID, nil, http.StatusOK)["group"].(map[string]any)
			if group["can_cancel"] == true {
				status, _ := client.Do(t, http.MethodPost, "/api/tasks/"+groupID+"/cancel", map[string]any{})
				if status != http.StatusOK && status != http.StatusForbidden {
					t.Errorf("stop unfinished model task: HTTP %d", status)
				}
			}
			client.Must(t, http.MethodDelete, "/api/tasks/"+groupID, nil, http.StatusNoContent)
		})
		deadline := time.NewTimer(3 * time.Minute)
		defer deadline.Stop()
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for answer.Status == "queued" || answer.Status == "running" {
			select {
			case <-deadline.C:
				t.Fatal("real model task did not finish within three minutes")
			case <-ticker.C:
				client.JSON(t, http.MethodGet, "/api/prefill-tasks/"+answer.ID, nil, http.StatusOK, &answer)
			}
		}
		if answer.Status != "succeeded" || answer.Result == nil || len(answer.Result.Items) != 1 ||
			answer.Result.Items[0].SourceID != sourceID || strings.TrimSpace(answer.Result.Items[0].Translation) == "" {
			t.Fatalf("model task did not deliver a usable matching result: status=%s", answer.Status)
		}
		if answer.QueuedAt.IsZero() || answer.StartedAt == nil || answer.FinishedAt == nil ||
			answer.StartedAt.Before(answer.QueuedAt) || answer.FinishedAt.Before(*answer.StartedAt) {
			t.Fatal("task lifecycle timestamps are missing or out of order")
		}
		if len(answer.Captured) != 1 || answer.Captured[0].ID != sourceID || answer.Captured[0].Raw != "こんにちは" {
			t.Fatal("result did not retain its exact saved source baseline")
		}
		before := readEditingPage(t, client, pageID)
		if len(before) != 1 || before[0].Translation != nil || before[0].Proof != nil {
			t.Fatal("model result was persisted without user saving")
		}

		peer := testkit.SessionAs(t, testkit.Accounts(t)[1])
		peerID := responseID(t, peer.Map(t, http.MethodGet, "/api/me", nil, http.StatusOK))
		var roles []map[string]any
		client.JSON(t, http.MethodGet, "/api/teams/"+w.teamID+"/roles", nil, http.StatusOK, &roles)
		readerID := ""
		for _, role := range roles {
			if role["template_code"] == "reader" {
				readerID = responseID(t, role)
			}
		}
		if readerID == "" {
			t.Fatal("no reader role")
		}
		membership := client.Map(t, http.MethodPut, "/api/teams/"+w.teamID+"/members", map[string]any{
			"user_id": peerID, "role_id": readerID, "expected_version": 0,
		}, http.StatusOK)
		t.Cleanup(func() {
			client.Must(t, http.MethodPut, "/api/teams/"+w.teamID+"/members", map[string]any{
				"user_id": peerID, "role_id": readerID, "active": false, "expected_version": membership["version"],
			}, http.StatusOK)
		})
		var private receipt
		peer.JSON(t, http.MethodGet, "/api/prefill-tasks/"+answer.ID, nil, http.StatusOK, &private)
		if private.Status != "succeeded" || private.Result != nil || len(private.Captured) != 0 {
			t.Fatal("another reader received a private draft result")
		}

		translated := answer.Result.Items[0].Translation
		saveEditing(t, client, w.projectID, pageEdit{PageID: pageID, Entries: []entryEdit{{SourceID: sourceID, Translation: &textEdit{Content: translated}}}})
		after := readEditingPage(t, client, pageID)
		if len(after) != 1 || after[0].Raw != before[0].Raw || after[0].Translation == nil || after[0].Translation.Content != translated ||
			after[0].Translation.CreatedBy == "" || after[0].Proof != nil {
			t.Fatal("ordinary saving did not confirm exactly the returned translation")
		}
	})

	t.Run("real term extraction respects saved context and existing standard terms", func(t *testing.T) {
		w := newWorkspace(t, client)
		pageID := createEditingPage(t, client, w.projectID)
		source := client.Map(t, http.MethodPost, "/api/pages/"+pageID+"/sources", map[string]any{
			"raw": "東条浅草は主人公の同級生で、運動が得意な男子です。クラスメイトの楠木由香は図書委員の女子です。",
		}, http.StatusCreated)
		saveEditing(t, client, w.projectID, pageEdit{PageID: pageID, Entries: []entryEdit{{SourceID: responseID(t, source),
			Translation: &textEdit{Content: "东条浅草是主角的男同学，体育优秀。同班女生楠木由香是图书委员。"},
			Proof:       &textEdit{Content: "东条浅草是主角的男同学，擅长体育；同班女生楠木由香担任图书委员。"},
		}}})
		base := client.Map(t, http.MethodGet, "/api/project-sets/"+w.workID+"/term-base", nil, http.StatusOK)
		baseID := responseID(t, base)
		existing := client.Map(t, http.MethodPost, "/api/term-bases/"+baseID+"/terms", map[string]any{
			"source": "東条浅草", "target": "东条浅草", "tip": "主角的同学，男，体育优秀", "type": 1, "source_project_id": w.projectID,
		}, http.StatusCreated)
		termIDs := []string{responseID(t, existing)}
		t.Cleanup(func() {
			for _, id := range termIDs {
				client.Must(t, http.MethodDelete, "/api/terms/"+id, nil, http.StatusOK)
			}
		})
		receipt := client.Map(t, http.MethodPost, "/api/projects/"+w.projectID+"/extract-terms", map[string]any{}, http.StatusAccepted)
		groupID := receipt["group_id"].(string)
		t.Cleanup(func() {
			group := client.Map(t, http.MethodGet, "/api/tasks/"+groupID, nil, http.StatusOK)["group"].(map[string]any)
			if group["can_cancel"] == true {
				client.Do(t, http.MethodPost, "/api/tasks/"+groupID+"/cancel", map[string]any{})
			}
			client.Must(t, http.MethodDelete, "/api/tasks/"+groupID, nil, http.StatusNoContent)
		})
		deadline := time.NewTimer(3 * time.Minute)
		defer deadline.Stop()
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		var detail map[string]any
		for {
			detail = client.Map(t, http.MethodGet, "/api/tasks/"+groupID, nil, http.StatusOK)
			status := detail["group"].(map[string]any)["status"]
			if status == "succeeded" {
				break
			}
			if status != "queued" && status != "running" {
				t.Fatalf("term extraction ended as %v", status)
			}
			select {
			case <-deadline.C:
				t.Fatal("term extraction did not finish within three minutes")
			case <-ticker.C:
			}
		}
		item := detail["items"].([]any)[0].(map[string]any)
		task := client.Map(t, http.MethodGet, "/api/term-tasks/"+item["task_id"].(string), nil, http.StatusOK)
		result, ok := task["result"].(map[string]any)
		if !ok {
			t.Fatal("successful extraction did not deliver its proposals")
		}
		proposals := result["proposals"].([]any)
		foundNew := false
		for _, raw := range proposals {
			term := raw.(map[string]any)
			if term["source"] == "東条浅草" {
				t.Fatal("model proposed an already saved standard term")
			}
			if term["source"] == "楠木由香" {
				foundNew = term["target"] == "楠木由香" && term["type"] == float64(1) && term["tip"] != ""
			}
		}
		if !foundNew {
			t.Fatal("new named character lost its saved translation, type or context")
		}
		var before []savedTerm
		client.JSON(t, http.MethodGet, "/api/term-bases/"+baseID+"/terms", nil, http.StatusOK, &before)
		if len(before) != 1 {
			t.Fatal("model proposals were saved without confirmation")
		}
		applied := client.Map(t, http.MethodPost, "/api/projects/"+w.projectID+"/extracted-terms/apply", map[string]any{
			"base_id": baseID, "terms": proposals,
		}, http.StatusOK)
		added := applied["added"].(map[string]any)["terms"].([]any)
		for _, value := range added {
			termIDs = append(termIDs, responseID(t, value.(map[string]any)))
		}
		if len(added) != len(proposals) {
			t.Fatal("confirmation did not save the new term collection")
		}
	})
}
