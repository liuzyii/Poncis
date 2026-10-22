//go:build api

package api_test

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	testkit "poncis/backend/test"
)

type savedText struct {
	ID          string    `json:"id"`
	SourceID    string    `json:"source_id"`
	Content     string    `json:"content"`
	CreatedBy   string    `json:"created_by"`
	CreatorName string    `json:"creator_name"`
	CreatedAt   time.Time `json:"created_at"`
}

type pageSource struct {
	ID           string     `json:"id"`
	PageID       string     `json:"page_id"`
	Order        int        `json:"order"`
	Raw          string     `json:"raw"`
	X            *float64   `json:"x"`
	Y            *float64   `json:"y"`
	PositionType *string    `json:"position_type"`
	Translation  *savedText `json:"translation"`
	Proof        *savedText `json:"proof"`
}

type entryEdit struct {
	SourceID    string         `json:"source_id,omitempty"`
	ClientKey   string         `json:"client_key,omitempty"`
	Source      map[string]any `json:"source,omitempty"`
	Translation *textEdit      `json:"translation,omitempty"`
	Proof       *textEdit      `json:"proof,omitempty"`
}

type textEdit struct {
	Content string `json:"content"`
}
type pageEdit struct {
	PageID  string      `json:"page_id"`
	Entries []entryEdit `json:"entries"`
}

type savedPages struct {
	Pages []struct {
		PageID    string            `json:"page_id"`
		SourceIDs map[string]string `json:"source_ids"`
	} `json:"pages"`
}

func editableProject(t *testing.T, client *testkit.Client) string {
	t.Helper()
	var projects []struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	}
	client.JSON(t, http.MethodGet, "/api/projects?limit=500", nil, http.StatusOK, &projects)
	for _, project := range projects {
		if project.Status == "archived" {
			continue
		}
		var details struct {
			Permissions []string `json:"permissions"`
		}
		client.JSON(t, http.MethodGet, "/api/projects/"+project.ID, nil, http.StatusOK, &details)
		if slices.Contains(details.Permissions, "file.edit") && slices.Contains(details.Permissions, "translation.select") {
			return project.ID
		}
	}
	t.Fatal("development account needs a writable project with page, translation and proof permissions")
	return ""
}

func createEditingPage(t *testing.T, client *testkit.Client, projectID string) string {
	t.Helper()
	page := client.Map(t, http.MethodPost, "/api/projects/"+projectID+"/pages", map[string]any{
		"name": fmt.Sprintf("api-e2e-%d", time.Now().UnixNano()), "kind": "text",
	}, http.StatusCreated)
	id, ok := page["id"].(string)
	if !ok || id == "" {
		t.Fatal("page creation returned no identity")
	}
	t.Cleanup(func() {
		status, _ := client.Do(t, http.MethodDelete, "/api/pages/"+id, nil)
		if status != http.StatusNoContent && status != http.StatusNotFound {
			t.Errorf("remove test page %s: HTTP %d", id, status)
		}
	})
	return id
}

func saveEditing(t *testing.T, client *testkit.Client, projectID string, pages ...pageEdit) savedPages {
	t.Helper()
	var out savedPages
	client.JSON(t, http.MethodPost, "/api/projects/"+projectID+"/edits", map[string]any{"pages": pages}, http.StatusOK, &out)
	return out
}

func readEditingPage(t *testing.T, client *testkit.Client, pageID string) []pageSource {
	t.Helper()
	var details struct {
		Sources []pageSource `json:"sources"`
	}
	client.JSON(t, http.MethodGet, "/api/pages/"+pageID, nil, http.StatusOK, &details)
	if details.Sources == nil {
		t.Fatal("page sources must be an array")
	}
	for i, source := range details.Sources {
		if source.ID == "" || source.PageID != pageID || source.Order != i+1 {
			t.Fatalf("invalid identity or non-contiguous page order: %+v", details.Sources)
		}
	}
	return details.Sources
}

func TestAPIEditing(t *testing.T) {
	client := testkit.Session(t)
	projectID := editableProject(t, client)
	pageID, otherPageID := createEditingPage(t, client, projectID), createEditingPage(t, client, projectID)
	me := client.Map(t, http.MethodGet, "/api/me", nil, http.StatusOK)
	actorID := me["id"].(string)

	// A single save may create several dirty pages and must map each temporary key
	// to a real identity, even when two originals contain exactly the same text.
	initial := saveEditing(t, client, projectID,
		pageEdit{pageID, []entryEdit{
			{ClientKey: "first", Source: map[string]any{"raw": "同じ原文", "x": 0.123456, "y": 0.987654}, Translation: &textEdit{"译文一"}, Proof: &textEdit{"校对一"}},
			{ClientKey: "second", Source: map[string]any{"raw": "同じ原文"}},
			{ClientKey: "separator", Source: map[string]any{"raw": " "}},
		}},
		pageEdit{otherPageID, []entryEdit{{ClientKey: "other", Source: map[string]any{"raw": "別のページ"}}}},
	)
	ids := map[string]string{}
	for _, page := range initial.Pages {
		for key, id := range page.SourceIDs {
			ids[key] = id
		}
	}
	if len(ids) != 4 || ids["first"] == "" || ids["first"] == ids["second"] {
		t.Fatalf("invalid temporary identity mapping: %v", ids)
	}
	sources := readEditingPage(t, client, pageID)
	if len(sources) != 3 || sources[0].ID != ids["first"] || sources[1].ID != ids["second"] || sources[0].X == nil || *sources[0].X != 0.1235 || sources[0].Y == nil || *sources[0].Y != 0.9877 {
		t.Fatalf("created page content/coordinates: %+v", sources)
	}
	assertCurrent := func(translation, proof string) {
		t.Helper()
		for _, source := range readEditingPage(t, client, pageID) {
			if source.ID != ids["first"] {
				continue
			}
			if source.Translation == nil || source.Proof == nil || source.Translation.Content != translation || source.Proof.Content != proof {
				t.Fatalf("independent current texts: %+v", source)
			}
			for _, text := range []*savedText{source.Translation, source.Proof} {
				if text.ID == "" || text.SourceID != source.ID || text.CreatedBy != actorID || text.CreatorName == "" || text.CreatedAt.IsZero() {
					t.Fatalf("saved text lost attribution: %+v", text)
				}
			}
			return
		}
		t.Fatal("saved source disappeared")
	}
	assertCurrent("译文一", "校对一")
	firstTranslation, firstProof := sources[0].Translation.ID, sources[0].Proof.ID
	var progress struct {
		Required   int `json:"required_count"`
		Translated int `json:"translated_count"`
		Proofread  int `json:"proofread_count"`
	}
	client.JSON(t, http.MethodGet, testkit.Query("/api/projects/"+projectID+"/progress", "scope_page_id", pageID), nil, http.StatusOK, &progress)
	if progress.Required != 2 || progress.Translated != 1 || progress.Proofread != 1 {
		t.Fatalf("page progress includes separator or misses independent proof: %+v", progress)
	}

	// Inserting/reordering changes positions, while saved text remains attached to
	// its original source ID. Deleting the middle source compacts the order again.
	inserted := saveEditing(t, client, projectID, pageEdit{pageID, []entryEdit{
		{ClientKey: "inserted", Source: map[string]any{"raw": "挿入した原文", "order": 1}},
		{SourceID: ids["first"], Source: map[string]any{"order": 2}},
	}})
	ids["inserted"] = inserted.Pages[0].SourceIDs["inserted"]
	sources = readEditingPage(t, client, pageID)
	want := []string{ids["inserted"], ids["first"], ids["second"], ids["separator"]}
	got := []string{}
	for _, source := range sources {
		got = append(got, source.ID)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("inserted/reordered page: got %v want %v", got, want)
	}
	assertCurrent("译文一", "校对一")
	client.Must(t, http.MethodDelete, "/api/sources/"+ids["second"], nil, http.StatusNoContent)
	if got := readEditingPage(t, client, pageID); len(got) != 3 || got[2].ID != ids["separator"] {
		t.Fatalf("delete did not preserve remaining identities: %+v", got)
	}

	// A malformed later page must roll back earlier writes from the same save.
	client.Must(t, http.MethodPost, "/api/projects/"+projectID+"/edits", map[string]any{"pages": []pageEdit{
		{pageID, []entryEdit{{SourceID: ids["first"], Translation: &textEdit{"必须回滚"}}}},
		{otherPageID, []entryEdit{{SourceID: ids["other"], Translation: &textEdit{strings.Repeat("字", 1001)}}}},
	}}, http.StatusBadRequest)
	assertCurrent("译文一", "校对一")
	client.Must(t, http.MethodPost, "/api/projects/"+projectID+"/edits", map[string]any{"pages": []pageEdit{
		{otherPageID, []entryEdit{{SourceID: ids["first"], Translation: &textEdit{"跨页错误"}}}},
	}}, http.StatusBadRequest)
	if got := readEditingPage(t, client, otherPageID); len(got) != 1 || got[0].Translation != nil {
		t.Fatalf("foreign source changed another page: %+v", got)
	}

	// Translation and proofreading have separate append-only histories. Restoring
	// an old record creates a new current record without mutating either history.
	saveEditing(t, client, projectID, pageEdit{pageID, []entryEdit{{SourceID: ids["first"], Translation: &textEdit{"译文二"}, Proof: &textEdit{"校对二"}}}})
	assertCurrent("译文二", "校对二")
	client.Must(t, http.MethodPost, "/api/sources/"+ids["other"]+"/translations/"+firstTranslation+"/restore", nil, http.StatusNotFound)
	for _, kind := range []string{"translations", "proofs"} {
		oldID, oldContent, newContent := firstTranslation, "译文一", "译文二"
		if kind == "proofs" {
			oldID, oldContent, newContent = firstProof, "校对一", "校对二"
		}
		var history []savedText
		path := "/api/sources/" + ids["first"] + "/" + kind
		client.JSON(t, http.MethodGet, path, nil, http.StatusOK, &history)
		if len(history) != 2 || history[0].Content != newContent || history[1].ID != oldID || history[1].Content != oldContent {
			t.Fatalf("%s immutable history: %+v", kind, history)
		}
		var restored savedText
		client.JSON(t, http.MethodPost, path+"/"+oldID+"/restore", nil, http.StatusOK, &restored)
		if restored.ID == oldID || restored.ID == history[0].ID || restored.Content != oldContent {
			t.Fatalf("restore rewrote a history row: %+v", restored)
		}
		client.JSON(t, http.MethodGet, path, nil, http.StatusOK, &history)
		if len(history) != 3 || history[0].ID != restored.ID || history[2].ID != oldID {
			t.Fatalf("restored history: %+v", history)
		}
	}
	assertCurrent("译文一", "校对一")

	comment := client.Map(t, http.MethodPost, "/api/sources/"+ids["first"]+"/comments", map[string]any{"content": "需要核对"}, http.StatusCreated)
	commentID, version := comment["id"].(string), comment["version"]
	updated := client.Map(t, http.MethodPatch, "/api/comments/"+commentID, map[string]any{"content": "已核对", "expected_version": version}, http.StatusOK)
	client.Must(t, http.MethodPatch, "/api/comments/"+commentID, map[string]any{"content": "过时修改", "expected_version": version}, http.StatusConflict)
	var comments []struct {
		Content string `json:"content"`
	}
	client.JSON(t, http.MethodGet, "/api/sources/"+ids["first"]+"/comments", nil, http.StatusOK, &comments)
	if len(comments) != 1 || comments[0].Content != "已核对" || updated["version"] == version {
		t.Fatalf("stale comment overwrote current content: %+v", comments)
	}
	client.Must(t, http.MethodDelete, "/api/comments/"+commentID, map[string]any{"expected_version": updated["version"]}, http.StatusNoContent)
	client.JSON(t, http.MethodGet, "/api/sources/"+ids["first"]+"/comments", nil, http.StatusOK, &comments)
	if len(comments) != 0 {
		t.Fatal("deleted comment is still visible")
	}
	comment = client.Map(t, http.MethodPost, "/api/sources/"+ids["first"]+"/comments", map[string]any{"content": "随条目一起清理"}, http.StatusCreated)
	commentID, version = comment["id"].(string), comment["version"]

	// A stale clear preview cannot remove newly inserted entries. A fresh clear
	// removes the complete set and its dependent saved texts/comments.
	client.Must(t, http.MethodPost, "/api/pages/"+pageID+"/clear-sources", map[string]any{"sources": []any{map[string]any{"id": ids["first"]}}}, http.StatusConflict)
	if got := readEditingPage(t, client, pageID); len(got) != 3 {
		t.Fatalf("stale clear removed sources: %+v", got)
	}
	expected := []map[string]string{}
	for _, source := range readEditingPage(t, client, pageID) {
		expected = append(expected, map[string]string{"id": source.ID})
	}
	removed := client.Map(t, http.MethodPost, "/api/pages/"+pageID+"/clear-sources", map[string]any{"sources": expected}, http.StatusOK)
	if got := readEditingPage(t, client, pageID); len(got) != 0 || len(removed["removed_ids"].([]any)) != 3 {
		t.Fatalf("clear receipt/page disagree: %v %+v", removed, got)
	}
	client.Must(t, http.MethodGet, "/api/sources/"+ids["first"]+"/translations", nil, http.StatusNotFound)
	client.Must(t, http.MethodGet, "/api/sources/"+ids["first"]+"/comments", nil, http.StatusNotFound)
	client.Must(t, http.MethodPatch, "/api/comments/"+commentID, map[string]any{"content": "cannot revive", "expected_version": version}, http.StatusNotFound)
}
