//go:build api

package api_test

import (
	"net/http"
	"testing"

	testkit "poncis/backend/test"
)

func TestAPIValidation(t *testing.T) {
	client := testkit.Session(t)
	var projects []map[string]any
	client.JSON(t, http.MethodGet, "/api/projects", nil, http.StatusOK, &projects)
	if len(projects) == 0 {
		t.Fatal("development fixture has no project")
	}
	projectID := responseID(t, projects[0])

	for _, row := range []struct {
		name   string
		method string
		path   string
		body   any
		status int
	}{
		{"malformed resource id", http.MethodGet, "/api/projects/not-a-number", nil, http.StatusBadRequest},
		{"missing team name", http.MethodPost, "/api/teams", map[string]any{}, http.StatusBadRequest},
		{"unknown fields are rejected", http.MethodPost, "/api/teams", map[string]any{"name": "must-not-exist", "unexpected": true}, http.StatusBadRequest},
		{"invalid pagination is rejected", http.MethodGet, "/api/projects?limit=0", nil, http.StatusBadRequest},
		{"invalid cursor is rejected", http.MethodGet, "/api/projects?after=not-a-number", nil, http.StatusBadRequest},
		{"obsolete analysis option is rejected", http.MethodPost, "/api/projects/" + projectID + "/analysis", map[string]any{"mode": "text"}, http.StatusBadRequest},
		{"invalid prefill project", http.MethodPost, "/api/projects/not-a-number/prefill", map[string]any{}, http.StatusBadRequest},
		{"invalid export project", http.MethodPost, "/api/projects/not-a-number/exports", map[string]any{}, http.StatusBadRequest},
		{"missing page id", http.MethodGet, "/api/pages/999999999", nil, http.StatusNotFound},
	} {
		t.Run(row.name, func(t *testing.T) {
			client.Must(t, row.method, row.path, row.body, row.status)
		})
	}
	client.Must(t, http.MethodPost, "/api/teams", map[string]any{"name": "must-not-exist"}, http.StatusBadRequest,
		http.Header{"Content-Type": {"text/plain"}})
	client.Must(t, http.MethodPost, "/api/projects/"+projectID+"/assets", map[string]any{}, http.StatusBadRequest)
	client.Must(t, http.MethodPost, "/api/projects/"+projectID+"/assets", map[string]any{}, http.StatusBadRequest,
		http.Header{"Content-Type": {"multipart/form-data"}})
}
