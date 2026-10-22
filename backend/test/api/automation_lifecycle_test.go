//go:build api

package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/coder/websocket/wsjson"
	testkit "poncis/backend/test"
)

type automationGroupDetail struct {
	Group struct {
		ID, Status string
		Counts     struct{ Total, Queued, Running, Succeeded, Failed, Cancelled int }
	}
	Items []struct {
		TaskID   string `json:"task_id"`
		PageID   string `json:"page_id"`
		Status   string
		QueuedAt time.Time `json:"queued_at"`
	}
}

func automationDetail(t *testing.T, client *testkit.Client, id string) automationGroupDetail {
	t.Helper()
	var detail automationGroupDetail
	client.JSON(t, http.MethodGet, testkit.Query("/api/tasks/"+id, "limit", "100"), nil, http.StatusOK, &detail)
	return detail
}

func waitAutomationGroup(t *testing.T, client *testkit.Client, id string, ready func(automationGroupDetail) bool) automationGroupDetail {
	t.Helper()
	end := time.Now().Add(60 * time.Second)
	for time.Now().Before(end) {
		detail := automationDetail(t, client, id)
		if ready(detail) {
			return detail
		}
		if detail.Group.Counts.Queued+detail.Group.Counts.Running == 0 {
			t.Fatalf("task group ended as %s before the expected lifecycle state", detail.Group.Status)
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("task group did not reach the expected lifecycle state")
	return automationGroupDetail{}
}

func latestAutomationGroup(t *testing.T, client *testkit.Client, w workspace) string {
	t.Helper()
	list := client.Map(t, http.MethodGet, testkit.Query("/api/tasks", "team_id", w.teamID, "project_id", w.projectID, "kind", "prefill"), nil, http.StatusOK)
	rows := list["items"].([]any)
	if len(rows) == 0 {
		t.Fatal("accepted translation is missing from task management")
	}
	return rows[0].(map[string]any)["id"].(string)
}

func deleteAutomationGroups(t *testing.T, client *testkit.Client, ids *[]string) {
	t.Helper()
	t.Cleanup(func() {
		for _, id := range *ids {
			end := time.Now().Add(5 * time.Second)
			for {
				detail := automationDetail(t, client, id)
				if detail.Group.Counts.Running > 0 {
					status, _ := client.Do(t, http.MethodPost, "/api/tasks/"+id+"/cancel", map[string]any{})
					if status != http.StatusOK && status != http.StatusForbidden && status != http.StatusConflict {
						t.Errorf("clean up running task group: cancel returned HTTP %d", status)
						break
					}
				}
				status, _ := client.Do(t, http.MethodDelete, "/api/tasks/"+id, nil)
				if status == http.StatusNoContent {
					break
				}
				if status != http.StatusConflict || time.Now().After(end) {
					t.Errorf("clean up task group: deletion returned HTTP %d", status)
					break
				}
				time.Sleep(25 * time.Millisecond)
			}
		}
	})
}

// This uses the normal archive/restore controls to produce partial failure, without
// changing database task state or replacing the queue, model or result store.
func TestAPIAutomationBatchLifecycle(t *testing.T) {
	client := testkit.Session(t)
	w := newWorkspace(t, client)
	const original = "こんにちは" // Existing development source 200082, page 200081.
	var pages []pageEdit
	for i := 0; i < 24; i++ {
		page := client.Map(t, http.MethodPost, "/api/projects/"+w.projectID+"/pages", map[string]any{"name": fmt.Sprintf("batch-%02d.png", i), "kind": "image"}, http.StatusCreated)
		id := responseID(t, page)
		t.Cleanup(func() { client.Must(t, http.MethodDelete, "/api/pages/"+id, nil, http.StatusNoContent) })
		pages = append(pages, pageEdit{PageID: id, Entries: []entryEdit{{ClientKey: "line:" + id, Source: map[string]any{"raw": original}}}})
	}
	created := saveEditing(t, client, w.projectID, pages...)
	sources := map[string]string{}
	for _, page := range created.Pages {
		sources[page.PageID] = page.SourceIDs["line:"+page.PageID]
	}
	groups := []string{}
	deleteAutomationGroups(t, client, &groups)
	setStatus := func(status string) {
		current := client.Map(t, http.MethodGet, "/api/projects/"+w.projectID, nil, http.StatusOK)["project"].(map[string]any)
		client.Must(t, http.MethodPatch, "/api/projects/"+w.projectID, map[string]any{"status": status, "expected_version": current["version"]}, http.StatusOK)
	}
	t.Cleanup(func() {
		current := client.Map(t, http.MethodGet, "/api/projects/"+w.projectID, nil, http.StatusOK)["project"].(map[string]any)
		if current["status"] == "archived" {
			setStatus("active")
		}
	})
	submit := func() string {
		receipt := client.Map(t, http.MethodPost, "/api/projects/"+w.projectID+"/prefill", map[string]any{}, http.StatusAccepted)
		if len(receipt["task_ids"].([]any)) != len(pages) {
			t.Fatal("batch did not admit every eligible page")
		}
		id := latestAutomationGroup(t, client, w)
		groups = append(groups, id)
		return id
	}
	cancelled := submit()
	active := waitAutomationGroup(t, client, cancelled, func(d automationGroupDetail) bool { return d.Group.Counts.Running > 0 && d.Group.Counts.Queued > 0 })
	queuedID := ""
	for _, item := range active.Items {
		if item.Status == "queued" {
			queuedID = item.TaskID
		}
	}
	if queuedID == "" {
		t.Fatal("queued member is absent from full batch details")
	}
	status, raw := client.Do(t, http.MethodPost, "/api/prefill-tasks/"+queuedID+"/cancel", map[string]any{})
	if status == http.StatusOK {
		// A real worker may claim the observed queued task before this request.
		// Cancellation is valid only if the response proves it actually started.
		var raced struct {
			Status    string
			StartedAt *time.Time `json:"started_at"`
		}
		if json.Unmarshal(raw, &raced) != nil || raced.Status != "cancelled" || raced.StartedAt == nil {
			t.Fatal("a queued task was cancelled without first entering running")
		}
	} else if status != http.StatusConflict {
		t.Fatalf("queued cancellation returned unexpected HTTP %d", status)
	}
	client.Must(t, http.MethodPost, "/api/tasks/"+cancelled+"/cancel", map[string]any{}, http.StatusOK)
	stopped := automationDetail(t, client, cancelled)
	if stopped.Group.Status != "cancelled" || stopped.Group.Counts.Queued+stopped.Group.Counts.Running != 0 || stopped.Group.Counts.Cancelled == 0 {
		t.Fatal("batch cancellation left admitted pages active", stopped.Group)
	}
	queued := client.Map(t, http.MethodGet, "/api/prefill-tasks/"+queuedID, nil, http.StatusOK)
	// A queued member may have completed before cancellation acquired its lock.
	// Such a terminal result must remain immutable; no member may remain active.
	if queued["status"] != "cancelled" && queued["status"] != "succeeded" && queued["status"] != "failed" {
		t.Fatal("batch left the observed queued page active")
	}
	if queued["status"] == "cancelled" && queued["result"] != nil {
		t.Fatal("cancelled page retained a result")
	}
	for _, page := range pages {
		if readEditingPage(t, client, page.PageID)[0].Translation != nil {
			t.Fatal("cancelled inference wrote a translation")
		}
	}

	partial := submit()
	waitAutomationGroup(t, client, partial, func(d automationGroupDetail) bool {
		return d.Group.Counts.Succeeded > 0 && d.Group.Counts.Queued+d.Group.Counts.Running > 0
	})
	setStatus("archived")
	failed := waitAutomationGroup(t, client, partial, func(d automationGroupDetail) bool { return d.Group.Counts.Queued+d.Group.Counts.Running == 0 })
	if failed.Group.Counts.Succeeded == 0 || failed.Group.Counts.Failed == 0 {
		t.Fatal("archive did not preserve completed pages alongside failed pages", failed.Group)
	}
	setStatus("active")
	oldTasks := map[string]string{}
	changedPage := ""
	var oldQueued time.Time
	for _, item := range failed.Items {
		if item.Status == "failed" {
			oldTasks[item.PageID] = item.TaskID
			if changedPage == "" {
				changedPage = item.PageID
				oldQueued = item.QueuedAt
			}
		}
	}
	revised := original + "\n" + original
	saveEditing(t, client, w.projectID, pageEdit{PageID: changedPage, Entries: []entryEdit{{SourceID: sources[changedPage], Source: map[string]any{"raw": revised}}}})
	retry := client.Map(t, http.MethodPost, "/api/tasks/"+partial+"/retry-failed", map[string]any{}, http.StatusAccepted)
	retryID, ok := retry["group_id"].(string)
	if !ok || retryID == "" || retryID == partial || retry["changed"] != float64(len(oldTasks)) {
		t.Fatal("retry did not create a new group for exactly the failed pages")
	}
	groups = append(groups, retryID)
	retried := waitAutomationGroup(t, client, retryID, func(d automationGroupDetail) bool { return d.Group.Counts.Queued+d.Group.Counts.Running == 0 })
	if retried.Group.Status != "succeeded" || len(retried.Items) != len(oldTasks) {
		t.Fatal("failed-page retry did not complete", retried.Group)
	}
	for _, item := range retried.Items {
		if oldTasks[item.PageID] == "" || oldTasks[item.PageID] == item.TaskID {
			t.Fatal("retry included a completed page or reused an old task")
		}
		task := client.Map(t, http.MethodGet, "/api/prefill-tasks/"+item.TaskID, nil, http.StatusOK)
		if task["retry_count"] != float64(1) || task["result"] == nil {
			t.Fatal("new retry lost its count or private result")
		}
		if item.PageID == changedPage {
			if !item.QueuedAt.After(oldQueued) {
				t.Fatal("retry reused its original queue timestamp")
			}
			captured := task["captured_sources"].([]any)
			if len(captured) != 1 || captured[0].(map[string]any)["raw"] != revised {
				t.Fatal("retry did not use the currently saved original")
			}
		}
	}
	unchanged := automationDetail(t, client, partial)
	if unchanged.Group.Counts != failed.Group.Counts || len(unchanged.Items) != len(failed.Items) {
		t.Fatal("retry rewrote the old group's lifecycle records")
	}
	for i, item := range unchanged.Items {
		if item != failed.Items[i] {
			t.Fatal("retry rewrote an old task identity, status or queue timestamp")
		}
	}
}

func TestAPIAutomationResultStream(t *testing.T) {
	client := testkit.Session(t)
	w := newWorkspace(t, client)
	pageID := createEditingPage(t, client, w.projectID)
	source := client.Map(t, http.MethodPost, "/api/pages/"+pageID+"/sources", map[string]any{"raw": "こんにちは"}, http.StatusCreated)
	sourceID := responseID(t, source)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	conn, _, err := client.Dial(ctx, testkit.Query("/ws", "project_id", w.projectID))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	events := make(chan map[string]any, 32)
	closed := make(chan error, 1)
	go func() {
		for {
			var event map[string]any
			if err := wsjson.Read(ctx, conn, &event); err != nil {
				closed <- err
				return
			}
			select {
			case events <- event:
			case <-ctx.Done():
				return
			}
		}
	}()
	if err := conn.Ping(ctx); err != nil {
		t.Fatal(err)
	}
	answer := client.Map(t, http.MethodPost, "/api/projects/"+w.projectID+"/prefill", map[string]any{}, http.StatusAccepted)
	ids := answer["task_ids"].([]any)
	if len(ids) != 1 {
		t.Fatal("project translation did not admit its one eligible page")
	}
	id := ids[0].(string)
	groups := []string{latestAutomationGroup(t, client, w)}
	deleteAutomationGroups(t, client, &groups)
	for {
		select {
		case event := <-events:
			if event["kind"] != "prefill_result" {
				continue
			}
			task := event["task"].(map[string]any)
			if event["object_id"] != id || event["project_id"] != w.projectID || task["id"] != id || task["status"] != "succeeded" {
				t.Fatal("result stream lost its task or scope identity")
			}
			items := task["result"].(map[string]any)["items"].([]any)
			if len(items) != 1 || items[0].(map[string]any)["source_id"] != sourceID || items[0].(map[string]any)["translation"] == "" {
				t.Fatal("result event has no applicable translation")
			}
			fetched := client.Map(t, http.MethodGet, "/api/prefill-tasks/"+id, nil, http.StatusOK)
			if fetched["status"] != "succeeded" || fetched["queued_at"] != task["queued_at"] {
				t.Fatal("push and typed read disagree on task identity")
			}
			if readEditingPage(t, client, pageID)[0].Translation != nil {
				t.Fatal("a delivered result was saved without confirmation")
			}
			return
		case err := <-closed:
			t.Fatal("result stream closed before delivery", err)
		case <-ctx.Done():
			t.Fatal("completed automation did not push its result")
		}
	}
}
