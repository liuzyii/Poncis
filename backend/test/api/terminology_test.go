//go:build api

package api_test

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	testkit "poncis/backend/test"
)

type savedTerm struct {
	ID                string    `json:"id"`
	TermBaseID        string    `json:"term_base_id"`
	Source            string    `json:"source"`
	Target            string    `json:"target"`
	Tip               string    `json:"tip"`
	Type              int       `json:"type"`
	SourceProjectName string    `json:"source_project_name"`
	CreatedBy         string    `json:"created_by"`
	CreatedAt         time.Time `json:"created_at"`
}

func TestAPITerminology(t *testing.T) {
	client := testkit.Session(t)
	projectID := editableProject(t, client)
	details := client.Map(t, http.MethodGet, "/api/projects/"+projectID, nil, http.StatusOK)
	project := details["project"].(map[string]any)
	workID := project["project_set_id"].(string)
	base := client.Map(t, http.MethodGet, "/api/project-sets/"+workID+"/term-base", nil, http.StatusOK)
	baseID := base["id"].(string)
	path := "/api/term-bases/" + baseID + "/terms"
	source := fmt.Sprintf("e2e-%d", time.Now().UnixNano())
	makeDraft := func(raw, target, tip string) map[string]any {
		return map[string]any{"source": raw, "target": target, "tip": tip, "type": 1}
	}

	// Only newly created terms are edited; the existing work's glossary remains intact.
	var first, other savedTerm
	draft := makeDraft(source, "测试姓名", "主角的同学，擅长体育")
	draft["source_project_id"] = projectID
	client.JSON(t, http.MethodPost, path, draft, http.StatusCreated, &first)
	cleanupIDs := map[string]bool{first.ID: true}
	t.Cleanup(func() {
		for id := range cleanupIDs {
			if id == "" {
				continue
			}
			status, _ := client.Do(t, http.MethodDelete, "/api/terms/"+id, nil)
			if status != http.StatusOK && status != http.StatusNotFound {
				t.Errorf("remove test term %s: HTTP %d", id, status)
			}
		}
	})
	if first.ID == "" || first.TermBaseID != baseID || first.SourceProjectName != project["name"] || first.CreatedBy == "" || first.CreatedAt.IsZero() {
		t.Fatalf("created term lost identity/provenance: %+v", first)
	}
	client.JSON(t, http.MethodPost, path, makeDraft(source+"-other", "另一个姓名", "用于冲突检查"), http.StatusCreated, &other)
	cleanupIDs[other.ID] = true
	client.Must(t, http.MethodPost, path, makeDraft(source, "不应覆盖的译法", "重复"), http.StatusConflict)

	// The public current list contains one standard translation per source. Editing
	// its description creates a new immutable record rather than rewriting history.
	current := func(raw string) savedTerm {
		t.Helper()
		var terms []savedTerm
		client.JSON(t, http.MethodGet, path+"?limit=500", nil, http.StatusOK, &terms)
		var found []savedTerm
		for _, term := range terms {
			if term.Source == raw {
				found = append(found, term)
			}
		}
		if len(found) != 1 {
			t.Fatalf("source %q has %d current entries", raw, len(found))
		}
		return found[0]
	}
	if got := current(source); got.ID != first.ID || got.Target != first.Target {
		t.Fatalf("duplicate create changed saved term: %+v", got)
	}
	var edited savedTerm
	client.JSON(t, http.MethodPatch, "/api/terms/"+first.ID, makeDraft(source, "统一姓名", "同学，男，体育优秀"), http.StatusOK, &edited)
	cleanupIDs[edited.ID] = true
	if edited.ID == first.ID || edited.Tip == first.Tip || edited.SourceProjectName != first.SourceProjectName {
		t.Fatalf("edit must append and preserve provenance: %+v", edited)
	}
	var history []savedTerm
	client.JSON(t, http.MethodGet, "/api/terms/"+first.ID+"/history", nil, http.StatusOK, &history)
	if len(history) != 2 || history[0].ID != first.ID || history[0].Target != first.Target || history[0].Tip != first.Tip || history[1].ID != edited.ID || history[1].Target != "统一姓名" {
		t.Fatalf("immutable term history: %+v", history)
	}
	if got := current(source); got.ID != edited.ID || got.Tip != edited.Tip {
		t.Fatalf("current glossary is stale: %+v", got)
	}
	client.Must(t, http.MethodPatch, "/api/terms/"+first.ID, makeDraft(source, "过时译法", ""), http.StatusNotFound)

	// Renaming to another existing source must fail atomically. A valid correction
	// starts a new natural group; the old original and all its old records disappear.
	client.Must(t, http.MethodPatch, "/api/terms/"+edited.ID, makeDraft(other.Source, "冲突译法", ""), http.StatusConflict)
	if got := current(source); got.ID != edited.ID || got.Target != edited.Target {
		t.Fatalf("conflicting rename damaged current term: %+v", got)
	}
	renamedSource := source + "-fixed"
	var renamed savedTerm
	client.JSON(t, http.MethodPatch, "/api/terms/"+edited.ID, makeDraft(renamedSource, "更正姓名", "更正原文后保留说明"), http.StatusOK, &renamed)
	cleanupIDs[renamed.ID] = true
	if got := current(renamedSource); got.ID != renamed.ID || got.SourceProjectName != first.SourceProjectName {
		t.Fatalf("renamed group: %+v", got)
	}
	client.Must(t, http.MethodGet, "/api/terms/"+first.ID+"/history", nil, http.StatusNotFound)
	client.JSON(t, http.MethodGet, "/api/terms/"+renamed.ID+"/history", nil, http.StatusOK, &history)
	if len(history) != 1 || history[0].ID != renamed.ID {
		t.Fatalf("renamed group retained old-original history: %+v", history)
	}
	client.Must(t, http.MethodDelete, "/api/terms/"+renamed.ID, nil, http.StatusOK)
	delete(cleanupIDs, renamed.ID)
	client.Must(t, http.MethodGet, "/api/terms/"+renamed.ID+"/history", nil, http.StatusNotFound)
	if got := current(other.Source); got.ID != other.ID || got.Target != other.Target {
		t.Fatalf("deleting one term damaged its neighbour: %+v", got)
	}
}
