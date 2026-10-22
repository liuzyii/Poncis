//go:build api

package api_test

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	testkit "poncis/backend/test"
)

type exportReceipt struct {
	ID              string     `json:"id"`
	ProjectID       string     `json:"project_id"`
	Status          string     `json:"status"`
	RetryCount      int        `json:"retry_count"`
	StorageBytes    int64      `json:"storage_bytes"`
	SizeBytes       *int64     `json:"size_bytes"`
	ArtifactAssetID *string    `json:"artifact_asset_id"`
	Available       bool       `json:"available"`
	QueuedAt        time.Time  `json:"queued_at"`
	StartedAt       *time.Time `json:"started_at"`
	FinishedAt      *time.Time `json:"finished_at"`
}

func waitExport(t *testing.T, client *testkit.Client, projectID, id, status string) exportReceipt {
	t.Helper()
	deadline := time.Now().Add(90 * time.Second)
	var last string
	for time.Now().Before(deadline) {
		var exports []exportReceipt
		client.JSON(t, http.MethodGet, "/api/projects/"+projectID+"/exports", nil, http.StatusOK, &exports)
		for _, item := range exports {
			if item.ID != id {
				continue
			}
			last = item.Status
			if last == status {
				return item
			}
			if last == "failed" || last == "succeeded" || last == "cancelled" {
				t.Fatalf("export %s: wanted %s, got %s", id, status, last)
			}
		}
		time.Sleep(250 * time.Millisecond)
	}
	t.Fatalf("export %s did not reach %s within 90 seconds (last=%s)", id, status, last)
	return exportReceipt{}
}

func exportGroup(t *testing.T, client *testkit.Client, w workspace, id string) (string, map[string]any) {
	t.Helper()
	groups := client.Map(t, http.MethodGet, testkit.Query("/api/tasks", "team_id", w.teamID, "project_id", w.projectID, "kind", "export"), nil, http.StatusOK)
	for _, row := range groups["items"].([]any) {
		groupID := row.(map[string]any)["id"].(string)
		detail := client.Map(t, http.MethodGet, "/api/tasks/"+groupID, nil, http.StatusOK)
		for _, item := range detail["items"].([]any) {
			if item.(map[string]any)["task_id"] == id {
				return groupID, detail
			}
		}
	}
	t.Fatalf("export %s is missing from project task management", id)
	return "", nil
}

// The signed artifact is read without the browser cookie. Never print its URL:
// the query contains storage credentials even when a request fails.
func fetchExport(t *testing.T, address string) (int, []byte) {
	t.Helper()
	parsed, err := url.Parse(address)
	if err != nil || parsed.Host == "" || parsed.Scheme != "http" && parsed.Scheme != "https" {
		t.Fatal("artifact access returned an invalid URL")
	}
	client := http.Client{Timeout: 20 * time.Second}
	response, err := client.Get(address)
	if err != nil {
		t.Fatal("artifact download could not connect")
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal("artifact download was interrupted")
	}
	return response.StatusCode, body
}

func assertExportTimes(t *testing.T, item exportReceipt) {
	t.Helper()
	if item.QueuedAt.IsZero() || item.StartedAt == nil || item.FinishedAt == nil || item.StartedAt.Before(item.QueuedAt) || item.FinishedAt.Before(*item.StartedAt) {
		t.Fatalf("terminal export has invalid lifecycle timestamps: %+v", item)
	}
}

func TestAPIDeliveryFailureRetryAndDeletion(t *testing.T) {
	client := testkit.Session(t)
	w := newWorkspace(t, client)
	page := client.Map(t, http.MethodPost, "/api/projects/"+w.projectID+"/pages", map[string]any{"name": "export-e2e.png", "kind": "image"}, http.StatusCreated)
	pageID := responseID(t, page)
	t.Cleanup(func() { client.Must(t, http.MethodDelete, "/api/pages/"+pageID, nil, http.StatusNoContent) })
	created := saveEditing(t, client, w.projectID, pageEdit{pageID, []entryEdit{{ClientKey: "export-source", Source: map[string]any{"raw": "保存した原文"}, Translation: &textEdit{"首次导出缺少标记"}}}})
	sourceID := created.Pages[0].SourceIDs["export-source"]
	if sourceID == "" {
		t.Fatal("export source has no persisted identity")
	}
	pending := map[string]bool{}
	t.Cleanup(func() {
		for id := range pending {
			status, _ := client.Do(t, http.MethodDelete, "/api/exports/"+id, nil)
			if status == http.StatusConflict {
				client.Do(t, http.MethodPost, "/api/exports/"+id+"/cancel", nil)
				status, _ = client.Do(t, http.MethodDelete, "/api/exports/"+id, nil)
			}
			if status != http.StatusNoContent && status != http.StatusNotFound {
				t.Errorf("clean up export %s: HTTP %d", id, status)
			}
		}
	})
	accepted := client.Map(t, http.MethodPost, "/api/projects/"+w.projectID+"/exports", map[string]any{"format": "labelplus", "mode": "draft"}, http.StatusAccepted)
	failedID, ok := accepted["task_id"].(string)
	if !ok || failedID == "" {
		t.Fatal("export admission returned no task identity")
	}
	pending[failedID] = true
	failed := waitExport(t, client, w.projectID, failedID, "failed")
	assertExportTimes(t, failed)
	if failed.StorageBytes != 0 || failed.ArtifactAssetID != nil || failed.SizeBytes != nil || failed.Available || failed.RetryCount != 0 {
		t.Fatalf("failed export retained a partial artifact: %+v", failed)
	}
	failedGroup, detail := exportGroup(t, client, w, failedID)
	group := detail["group"].(map[string]any)
	if group["status"] != "failed" || group["can_retry"] != true || group["can_cancel"] != false || group["storage_bytes"] != float64(0) {
		t.Fatalf("failed export controls disagree with typed receipt: %v", group)
	}
	client.Must(t, http.MethodPost, "/api/exports/"+failedID+"/cancel", nil, http.StatusConflict)

	// Retry must consume the newly saved coordinates and translation, not the
	// rejected export's old input, and must leave that original failure immutable.
	latest := "重试采用当前已保存的译文"
	saveEditing(t, client, w.projectID, pageEdit{pageID, []entryEdit{{SourceID: sourceID, Source: map[string]any{"x": 0.123456, "y": 0.987654, "position_type": "outside"}, Translation: &textEdit{latest}}}})
	var receipt exportReceipt
	client.JSON(t, http.MethodPost, "/api/exports/"+failedID+"/retry", nil, http.StatusAccepted, &receipt)
	if receipt.ID == "" || receipt.ID == failedID || receipt.RetryCount != 1 || !receipt.QueuedAt.After(failed.QueuedAt) {
		t.Fatalf("retry did not create an independent task: %+v", receipt)
	}
	pending[receipt.ID] = true
	success := waitExport(t, client, w.projectID, receipt.ID, "succeeded")
	assertExportTimes(t, success)
	if success.RetryCount != 1 || !success.Available || success.ArtifactAssetID == nil || success.SizeBytes == nil || success.StorageBytes <= 0 || success.StorageBytes != *success.SizeBytes {
		t.Fatalf("completed artifact metadata: %+v", success)
	}
	if original := waitExport(t, client, w.projectID, failedID, "failed"); !original.FinishedAt.Equal(*failed.FinishedAt) || original.RetryCount != 0 {
		t.Fatal("retry rewrote the original task")
	}
	successGroup, detail := exportGroup(t, client, w, success.ID)
	group = detail["group"].(map[string]any)
	if group["status"] != "succeeded" || group["storage_bytes"] != float64(success.StorageBytes) || group["retry_count"] != float64(1) || group["can_retry"] != false {
		t.Fatalf("successful group lost artifact metadata: %v", group)
	}
	access := client.Map(t, http.MethodGet, "/api/assets/"+*success.ArtifactAssetID+"/access", nil, http.StatusOK)
	address, ok := access["url"].(string)
	if !ok || address == "" {
		t.Fatal("completed export has no download URL")
	}
	status, content := fetchExport(t, address)
	if status != http.StatusOK || int64(len(content)) != success.StorageBytes {
		t.Fatalf("artifact download differs from stored size: HTTP %d, %d bytes", status, len(content))
	}
	if !strings.Contains(string(content), ">>>>>>>>[export-e2e.png]<<<<<<<<\r\n") || !strings.Contains(string(content), "----------------[1]----------------[0.1235,0.9877,2]\r\n"+latest+"\r\n") || strings.Contains(string(content), "首次导出缺少标记") {
		t.Fatal("downloaded LabelPlus does not contain current saved text and four-decimal coordinates")
	}

	client.Must(t, http.MethodDelete, "/api/exports/"+success.ID, nil, http.StatusNoContent)
	delete(pending, success.ID)
	client.Must(t, http.MethodDelete, "/api/exports/"+failedID, nil, http.StatusNoContent)
	delete(pending, failedID)
	for _, id := range []string{successGroup, failedGroup} {
		client.Must(t, http.MethodGet, "/api/tasks/"+id, nil, http.StatusNotFound)
	}
	var remaining []exportReceipt
	client.JSON(t, http.MethodGet, "/api/projects/"+w.projectID+"/exports", nil, http.StatusOK, &remaining)
	if len(remaining) != 0 {
		t.Fatal("deleted exports remain in the project")
	}
	status, _ = client.Do(t, http.MethodGet, "/api/assets/"+*success.ArtifactAssetID+"/access", nil)
	if status != http.StatusServiceUnavailable && status != http.StatusNotFound {
		t.Fatalf("deleted export asset should be archived or absent: HTTP %d", status)
	}

	// Metadata disappearance alone is insufficient. The pre-existing signed URL
	// must become 404 after the real delayed object-cleanup job has run.
	t.Log("waiting for physical artifact deletion through the real cleanup queue")
	deadline := time.Now().Add(90 * time.Second)
	for time.Now().Before(deadline) {
		status, _ = fetchExport(t, address)
		if status == http.StatusNotFound {
			return
		}
		if status != http.StatusOK {
			t.Fatalf("cannot establish artifact deletion: HTTP %d", status)
		}
		time.Sleep(5 * time.Second)
	}
	t.Fatal("deleted export artifact still exists after 90 seconds")
}
