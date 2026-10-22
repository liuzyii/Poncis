//go:build api

package api_test

import (
	"net/http"
	"net/url"
	"testing"
	"time"

	testkit "poncis/backend/test"
)

// TestAPIResources checks the data used to open an existing translation workspace.
// Editing journeys separately verify that user writes change these projections.
func TestAPIResources(t *testing.T) {
	client := testkit.Session(t)
	var teams []struct {
		ID string `json:"id"`
	}
	client.JSON(t, http.MethodGet, "/api/teams", nil, http.StatusOK, &teams)
	if len(teams) == 0 || teams[0].ID == "" {
		t.Fatal("development account needs a visible team")
	}
	teamID := teams[0].ID
	for _, path := range []string{
		"/api/teams/" + teamID, "/api/teams/" + teamID + "/join-info",
		"/api/teams/" + teamID + "/members", "/api/teams/" + teamID + "/member-profiles",
		"/api/teams/" + teamID + "/roles", "/api/teams/" + teamID + "/access",
		"/api/teams/" + teamID + "/membership-requests", "/api/me/membership-requests",
	} {
		var value any
		client.JSON(t, http.MethodGet, path, nil, http.StatusOK, &value)
		if value == nil {
			t.Fatalf("workspace resource returned null: %s", path)
		}
	}
	var projects []listedProject
	client.JSON(t, http.MethodGet, "/api/projects?limit=500", nil, http.StatusOK, &projects)
	if len(projects) == 0 {
		t.Fatal("development account needs a visible project")
	}
	projectID := projects[0].ID
	statistics := client.Map(t, http.MethodGet, "/api/projects/"+projectID+"/statistics", nil, http.StatusOK)
	for _, key := range []string{"page_count", "source_count", "translated_count", "proofread_count", "source_characters", "translation_characters", "storage_bytes", "unmeasured_assets"} {
		value, ok := statistics[key].(float64)
		if !ok || value < 0 {
			t.Fatalf("invalid project statistic %s", key)
		}
	}
	progress := client.Map(t, http.MethodGet, "/api/projects/"+projectID+"/progress", nil, http.StatusOK)
	for progressKey, statisticKey := range map[string]string{"required_count": "source_count", "translated_count": "translated_count", "proofread_count": "proofread_count"} {
		if progress[progressKey] != statistics[statisticKey] {
			t.Fatalf("workspace progress and statistics disagree for %s", progressKey)
		}
	}
	var contributors []struct {
		UserID string `json:"user_id"`
		Name   string `json:"name"`
	}
	client.JSON(t, http.MethodGet, "/api/projects/"+projectID+"/contributors", nil, http.StatusOK, &contributors)
	for _, contributor := range contributors {
		if contributor.UserID == "" || contributor.Name == "" {
			t.Fatal("contributor lost attribution")
		}
	}
	var context struct {
		Base struct {
			ID           string `json:"id"`
			ProjectSetID string `json:"project_set_id"`
		} `json:"base"`
		Terms []savedTerm `json:"terms"`
	}
	client.JSON(t, http.MethodGet, "/api/projects/"+projectID+"/terms", nil, http.StatusOK, &context)
	if context.Base.ID == "" || context.Base.ProjectSetID != projects[0].ProjectSetID || context.Terms == nil {
		t.Fatal("workspace terminology is not bound to the project's work")
	}
	for _, term := range context.Terms {
		if term.TermBaseID != context.Base.ID {
			t.Fatal("workspace glossary leaked another work's term")
		}
	}
	var exports []struct {
		ProjectID string `json:"project_id"`
	}
	client.JSON(t, http.MethodGet, "/api/projects/"+projectID+"/exports", nil, http.StatusOK, &exports)
	if exports == nil {
		t.Fatal("export list must be an array")
	}
	for _, export := range exports {
		if export.ProjectID != projectID {
			t.Fatal("export list leaked another project")
		}
	}
	var pages []struct {
		ID        string  `json:"id"`
		ProjectID string  `json:"project_id"`
		AssetID   *string `json:"asset_id"`
	}
	client.JSON(t, http.MethodGet, "/api/projects/"+projectID+"/pages", nil, http.StatusOK, &pages)
	if pages == nil {
		t.Fatal("page list must be an array")
	}
	for _, page := range pages {
		if page.ID == "" || page.ProjectID != projectID {
			t.Fatal("page list lost identity or leaked another project")
		}
	}
	if len(pages) == 0 {
		return
	}
	readEditingPage(t, client, pages[0].ID)
	if pages[0].AssetID != nil {
		var access struct {
			URL       string    `json:"url"`
			ExpiresAt time.Time `json:"expires_at"`
		}
		client.JSON(t, http.MethodGet, "/api/assets/"+*pages[0].AssetID+"/access", nil, http.StatusOK, &access)
		parsed, err := url.Parse(access.URL)
		if err != nil || parsed.Scheme != "https" && parsed.Scheme != "http" || parsed.Host == "" || !access.ExpiresAt.After(time.Now()) {
			t.Fatal("page image has no valid, unexpired access URL")
		}
	}
}
