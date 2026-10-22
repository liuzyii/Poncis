//go:build api

package api_test

import (
	"encoding/json"
	"net/http"
	"strconv"
	"testing"

	testkit "poncis/backend/test"
)

type listedProject struct {
	ID             string `json:"id"`
	TeamID         string `json:"team_id"`
	ProjectSetID   string `json:"project_set_id"`
	SourceLanguage string `json:"source_language"`
	TargetLanguage string `json:"target_language"`
}

func TestAPIProjects(t *testing.T) {
	client := testkit.Session(t)
	var first []listedProject
	status, headers, body := client.Exchange(t, http.MethodGet, "/api/projects?limit=2", nil)
	if status != http.StatusOK {
		t.Fatalf("first project page: HTTP %d", status)
	}
	if err := json.Unmarshal(body, &first); err != nil {
		t.Fatal(err)
	}
	if len(first) == 0 || len(first) > 2 {
		t.Fatalf("project page size: %d", len(first))
	}
	lastID := int64(0)
	for _, project := range first {
		id, err := strconv.ParseInt(project.ID, 10, 64)
		if err != nil || id <= lastID || project.TeamID == "" || project.ProjectSetID == "" {
			t.Fatalf("project page identity/order: %+v", first)
		}
		lastID = id
	}
	var next []listedProject
	client.JSON(t, http.MethodGet, testkit.Query("/api/projects", "after", first[len(first)-1].ID, "limit", "2"), nil, http.StatusOK, &next)
	if cursor := headers.Get("X-Next-Cursor"); len(next) > 0 && cursor != first[len(first)-1].ID {
		t.Fatalf("UI cannot continue project pagination: cursor %q", cursor)
	}
	for _, project := range next {
		id, err := strconv.ParseInt(project.ID, 10, 64)
		if err != nil || id <= lastID {
			t.Fatalf("project cursor repeated or skipped backwards: %+v", next)
		}
		lastID = id
	}
	teamID := first[0].TeamID
	var scoped []listedProject
	client.JSON(t, http.MethodGet, testkit.Query("/api/projects", "team_id", teamID, "limit", "500"), nil, http.StatusOK, &scoped)
	if len(scoped) == 0 {
		t.Fatal("a visible project's team filter hid that project")
	}
	for _, project := range scoped {
		if project.TeamID != teamID {
			t.Fatalf("team filter leaked project: %+v", project)
		}
	}
	var details struct {
		Project    listedProject `json:"project"`
		ProjectSet struct {
			ID             string `json:"id"`
			SourceLanguage string `json:"source_language"`
			TargetLanguage string `json:"target_language"`
		} `json:"project_set"`
		Permissions []string `json:"permissions"`
	}
	client.JSON(t, http.MethodGet, "/api/projects/"+first[0].ID, nil, http.StatusOK, &details)
	if details.Project.ID != first[0].ID || details.Project.ProjectSetID != details.ProjectSet.ID || details.Project.SourceLanguage == "" || details.Project.SourceLanguage != details.ProjectSet.SourceLanguage || details.Project.TargetLanguage != details.ProjectSet.TargetLanguage || len(details.Permissions) == 0 {
		t.Fatalf("project detail lost scope, inherited languages or permissions: %+v", details)
	}
}
