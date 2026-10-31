//go:build api

package api_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"mime/multipart"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	testkit "poncis/backend/test"
)

type originalItem struct {
	ItemKey      string   `json:"item_key"`
	SourceID     string   `json:"source_id"`
	Content      string   `json:"content"`
	Order        int      `json:"order"`
	X            *float64 `json:"x"`
	Y            *float64 `json:"y"`
	PositionType *string  `json:"position_type"`
}

type originalReceipt struct {
	ID, Status string
	Captured   []pageSource `json:"captured_sources"`
	Result     *struct {
		Items []originalItem `json:"items"`
	}
}

func extractOriginals(t *testing.T, client *testkit.Client, pageID string) []originalItem {
	t.Helper()
	var receipt originalReceipt
	client.JSON(t, http.MethodPost, "/api/pages/"+pageID+"/analysis", map[string]any{}, http.StatusOK, &receipt)
	if receipt.ID == "" {
		t.Fatal("original extraction returned no task identity")
	}
	deadline := time.Now().Add(3 * time.Minute)
	for receipt.Status == "queued" || receipt.Status == "running" {
		if time.Now().After(deadline) {
			t.Fatal("original extraction did not reach a terminal state")
		}
		time.Sleep(250 * time.Millisecond)
		client.JSON(t, http.MethodGet, "/api/analysis-tasks/"+receipt.ID, nil, http.StatusOK, &receipt)
	}
	if receipt.Status != "succeeded" || receipt.Result == nil || len(receipt.Result.Items) == 0 {
		t.Fatalf("real image extraction did not produce usable output: task=%s status=%s", receipt.ID, receipt.Status)
	}
	if len(receipt.Captured) != 0 {
		t.Fatal("original extraction captured a nonempty page")
	}
	keys := map[string]bool{}
	for index, item := range receipt.Result.Items {
		if item.Order != index+1 || item.ItemKey == "" || keys[item.ItemKey] || strings.TrimSpace(item.Content) == "" {
			t.Fatal("extraction returned blank text, repeated identity or non-contiguous reading order")
		}
		keys[item.ItemKey] = true
		if item.PositionType == nil || (*item.PositionType != "inside" && *item.PositionType != "outside") {
			t.Fatal("extraction omitted a valid positioning type")
		}
		for _, coordinate := range []*float64{item.X, item.Y} {
			if coordinate == nil || math.IsNaN(*coordinate) || math.IsInf(*coordinate, 0) || *coordinate < 0 || *coordinate > 1 || math.Abs(*coordinate*10000-math.Round(*coordinate*10000)) > 1e-7 {
				t.Fatal("extraction returned missing or non-canonical marker coordinates")
			}
		}
		if item.SourceID != "" {
			t.Fatal("initialization assigned a saved source identity")
		}
	}
	if len(readEditingPage(t, client, pageID)) != 0 {
		t.Fatal("extracting originals persisted changes without ordinary saving")
	}
	return receipt.Result.Items
}

func TestAPIOriginalExtractionSavingJourney(t *testing.T) {
	client := testkit.Session(t)
	// The imported image and translations are read-only fixtures from the development database.
	const fixturePageID = "1894"
	fixture := readEditingPage(t, client, fixturePageID)
	if len(fixture) < 2 || fixture[0].Translation == nil || fixture[1].Translation == nil {
		t.Fatal("development image fixture needs its existing translations")
	}
	var detail struct {
		Page struct {
			AssetID string `json:"asset_id"`
		}
	}
	client.JSON(t, http.MethodGet, "/api/pages/"+fixturePageID, nil, http.StatusOK, &detail)
	if detail.Page.AssetID == "" {
		t.Fatal("development image fixture has no readable asset")
	}
	access := client.Map(t, http.MethodGet, "/api/assets/"+detail.Page.AssetID+"/access", nil, http.StatusOK)
	status, image := fetchExport(t, access["url"].(string))
	if status != http.StatusOK || len(image) == 0 {
		t.Fatal("the real image fixture could not be downloaded")
	}
	w := newWorkspace(t, client)
	projectID := w.projectID
	name := fmt.Sprintf("api-originals-%d.jpg", time.Now().UnixNano())
	var upload bytes.Buffer
	form := multipart.NewWriter(&upload)
	file, err := form.CreateFormFile("file", name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = file.Write(image); err != nil {
		t.Fatal(err)
	}
	if err = form.Close(); err != nil {
		t.Fatal(err)
	}
	response := client.Must(t, http.MethodPost, "/api/projects/"+projectID+"/assets", &upload, http.StatusCreated,
		http.Header{"Content-Type": {form.FormDataContentType()}, "Idempotency-Key": {name}})
	var asset struct{ ID string }
	if err = json.Unmarshal(response, &asset); err != nil || asset.ID == "" {
		t.Fatal("real image upload returned no usable asset identity")
	}
	assetID := asset.ID
	// There is no source-asset deletion API. The test page and tasks are removed;
	// this uploaded source stays attached to its archived test project.
	t.Logf("real source upload retained in archived test project: asset=%s bytes=%d", assetID, len(image))
	created := client.Map(t, http.MethodPost, "/api/projects/"+projectID+"/pages", map[string]any{
		"name": name, "kind": "image",
	}, http.StatusCreated)
	pageID := responseID(t, created)
	t.Cleanup(func() {
		groups := client.Map(t, http.MethodGet, testkit.Query("/api/tasks", "team_id", w.teamID, "page_id", pageID), nil, http.StatusOK)["items"].([]any)
		// Deleting our page settles its queued/running tasks before their groups are removed.
		client.Must(t, http.MethodDelete, "/api/pages/"+pageID, nil, http.StatusNoContent)
		for _, value := range groups {
			client.Must(t, http.MethodDelete, "/api/tasks/"+responseID(t, value.(map[string]any)), nil, http.StatusNoContent)
		}
		if !reflect.DeepEqual(readEditingPage(t, client, fixturePageID), fixture) {
			t.Error("the imported image fixture was changed")
		}
	})
	client.Must(t, http.MethodPut, "/api/pages/"+pageID+"/asset", map[string]any{"asset_id": assetID}, http.StatusOK)

	var first []originalItem
	if !t.Run("zero entries discover originals and ordinary saving creates stable sources", func(t *testing.T) {
		first = extractOriginals(t, client, pageID)
		if len(first) < 2 {
			t.Fatal("the real multi-entry image was reduced to fewer than two originals")
		}
		edits := make([]entryEdit, len(first))
		for index, item := range first {
			edits[index] = entryEdit{ClientKey: item.ItemKey, Source: map[string]any{
				"raw": item.Content, "order": item.Order, "x": *item.X, "y": *item.Y, "position_type": *item.PositionType,
			}}
		}
		receipt := saveEditing(t, client, projectID, pageEdit{PageID: pageID, Entries: edits})
		saved := readEditingPage(t, client, pageID)
		if len(saved) != len(first) || len(receipt.Pages) != 1 || len(receipt.Pages[0].SourceIDs) != len(first) {
			t.Fatal("saving discovered originals lost entries or their assigned identities")
		}
		for index, source := range saved {
			item := first[index]
			if source.ID != receipt.Pages[0].SourceIDs[item.ItemKey] || source.Raw != item.Content || source.Order != item.Order ||
				!reflect.DeepEqual(source.X, item.X) || !reflect.DeepEqual(source.Y, item.Y) || !reflect.DeepEqual(source.PositionType, item.PositionType) || source.Translation != nil || source.Proof != nil {
				t.Fatal("ordinary saving changed discovered content, position, order or assigned unrelated saved text")
			}
		}
	}) {
		return
	}

	t.Run("saved entries block initialization even when every original is blank", func(t *testing.T) {
		before := readEditingPage(t, client, pageID)
		client.Must(t, http.MethodPost, "/api/pages/"+pageID+"/analysis", map[string]any{}, http.StatusBadRequest)
		if !reflect.DeepEqual(readEditingPage(t, client, pageID), before) {
			t.Fatal("rejected repeat initialization changed saved entries")
		}
		edits := make([]entryEdit, len(before))
		for i, source := range before {
			edits[i] = entryEdit{SourceID: source.ID, Source: map[string]any{"raw": ""}}
		}
		edits[0].Translation = &textEdit{Content: fixture[0].Translation.Content}
		edits[0].Proof = &textEdit{Content: fixture[1].Translation.Content}
		saveEditing(t, client, projectID, pageEdit{PageID: pageID, Entries: edits})
		blank := readEditingPage(t, client, pageID)
		if len(blank) != len(before) || blank[0].Translation == nil || blank[0].Proof == nil {
			t.Fatal("saved translation/proof fixture was not established")
		}
		for _, source := range blank {
			if source.Raw != "" {
				t.Fatal("expected every existing original to be blank")
			}
		}
		client.Must(t, http.MethodPost, "/api/pages/"+pageID+"/analysis", map[string]any{}, http.StatusBadRequest)
		if !reflect.DeepEqual(readEditingPage(t, client, pageID), blank) {
			t.Fatal("rejected extraction changed existing entries or their saved translation/proof")
		}
	})
}
