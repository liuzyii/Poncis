package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"poncis/backend/internal/biz/editing"
	"poncis/backend/internal/biz/iam"
)

func TestOriginalProofreadingAndRestoreRoutesKeepThePublicContract(t *testing.T) {
	gin.SetMode(gin.ReleaseMode)
	const source int64 = 2440836320
	const translation int64 = 2491169177
	const history = "2524724415"
	const account int64 = 2524724415
	repo := &commandRepository{
		page: editing.SourcePage{Source: editing.Source{ID: source, ProjectID: 4106060478, FileVersionID: 2170419830, Content: "original", Version: 1, TextVersion: 1, Requirement: "required"}, Kind: "image", CurrentVersion: true},
		pair: editing.Pair{Source: editing.SourceState{ID: source, ProjectID: 4106060478, TextVersion: 1, CurrentVersion: true}, TargetProjectID: 4106060478, Exists: true, Current: editing.Translation{ID: translation, Content: "translation", ContributorID: 1216469057, Version: 1, SourceTextVersion: 1}},
	}
	service, err := editing.NewService(repo)
	if err != nil {
		t.Fatal(err)
	}
	a := &API{Dependencies: Dependencies{Editing: service}}
	router := gin.New()
	group := router.Group("/api", func(c *gin.Context) { c.Set("actor", iam.Account{ID: account}); c.Next() })
	a.registerEditing(group)
	request := func(method string, path string, body string) *httptest.ResponseRecorder {
		t.Helper()
		recorder := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(recorder, req)
		return recorder
	}
	for _, body := range []string{`{}`, `{"expected_version":null}`, `{"expected_version":0}`, `{"expected_version":1,"actor_id":"forged"}`, `{"expected_version":1,"line_break_after":true}`} {
		if response := request(http.MethodPatch, "/api/sources/"+strconv.FormatInt(source, 10), body); response.Code != 400 {
			t.Fatalf("invalid original patch returned %d: %s", response.Code, response.Body.String())
		}
	}
	response := request(http.MethodPatch, "/api/sources/"+strconv.FormatInt(source, 10), `{"expected_version":1,"content":"new original\nsecond line","clear_position":true}`)
	if response.Code != 200 {
		t.Fatalf("original edit returned %d: %s", response.Code, response.Body.String())
	}
	var original map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &original); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"id", "file_version_id", "order_key", "content", "x", "y", "position_type", "requirement", "archived", "text_version", "version"} {
		if _, ok := original[field]; !ok {
			t.Fatalf("missing source JSON field %s", field)
		}
	}
	if original["x"] != nil || original["y"] != nil || original["version"] != float64(2) || original["text_version"] != float64(2) {
		t.Fatal("original DTO changed version/null contract")
	}
	if original["content"] != "new original\nsecond line" {
		t.Fatal("original edit changed the user's line breaks")
	}
	if _, exists := original["line_break_after"]; exists {
		t.Fatal("removed line-break control leaked into the response")
	}
	if response := request(http.MethodPatch, "/api/sources/"+strconv.FormatInt(source, 10), `{"expected_version":1,"content":"stale"}`); response.Code != 409 {
		t.Fatal("stale original patch was not a conflict")
	}
	for _, body := range []string{`{}`, `{"expected_version":null}`, `{"expected_version":0}`, `{"expected_version":-1}`} {
		if response := request(http.MethodPut, "/api/translations/"+strconv.FormatInt(translation, 10)+"/selection", body); response.Code != 400 {
			t.Fatalf("invalid proofreading version returned %d", response.Code)
		}
	}
	if response := request(http.MethodPut, "/api/translations/"+strconv.FormatInt(translation, 10)+"/selection", `{"expected_version":1}`); response.Code != 200 || !repo.pair.Current.Selected || repo.pair.Current.SelectorID == nil || *repo.pair.Current.SelectorID != account {
		t.Fatalf("confirmation identity/route failed: %d %s", response.Code, response.Body.String())
	}
	if response := request(http.MethodDelete, "/api/translations/"+strconv.FormatInt(translation, 10)+"/selection", `{"expected_version":1}`); response.Code != 409 || !repo.pair.Current.Selected {
		t.Fatal("stale cancellation changed current confirmation")
	}
	if response := request(http.MethodDelete, "/api/translations/"+strconv.FormatInt(translation, 10)+"/selection", `{"expected_version":2}`); response.Code != 200 || repo.pair.Current.Selected || repo.pair.Current.SelectorID != nil {
		t.Fatal("DELETE did not withdraw confirmation")
	}
	if response := request(http.MethodPost, "/api/translations/"+strconv.FormatInt(translation, 10)+"/restore", `{"history_id":"`+history+`","expected_version":-1}`); response.Code != 400 {
		t.Fatal("negative restore compatibility version accepted")
	}
	for _, suffix := range []string{"", `,"expected_version":0`, `,"expected_version":1`} {
		response := request(http.MethodPost, "/api/translations/"+strconv.FormatInt(translation, 10)+"/restore", `{"history_id":"`+history+`"`+suffix+`}`)
		if response.Code != 200 || repo.pair.Current.ID != translation || repo.pair.Current.ContributorID != 1216469057 || repo.pair.Current.Content != "historical text" || repo.pair.Current.UpdatedBy == nil || *repo.pair.Current.UpdatedBy != account {
			t.Fatalf("human restore changed shared identity: %d %s", response.Code, response.Body.String())
		}
	}
	if response := request(http.MethodGet, "/api/sources/"+strconv.FormatInt(source, 10), ""); response.Code != 200 || !strings.Contains(response.Body.String(), "new original") {
		t.Fatal("original GET did not use the new reader")
	}
	if response := request(http.MethodGet, "/api/translations/"+strconv.FormatInt(translation, 10), ""); response.Code != 200 || !strings.Contains(response.Body.String(), "historical text") {
		t.Fatal("translation GET did not use the new reader")
	}
	for _, path := range []string{"/api/sources/" + strconv.FormatInt(source, 10) + "/history", "/api/translations/" + strconv.FormatInt(translation, 10) + "/history"} {
		if response := request(http.MethodGet, path, ""); response.Code != 200 || strings.TrimSpace(response.Body.String()) != "[]" {
			t.Fatalf("empty history changed public array contract: %d %s", response.Code, response.Body.String())
		}
	}
	if response := request(http.MethodGet, "/api/sources/"+strconv.FormatInt(source, 10)+"/translations", ""); response.Code != 400 {
		t.Fatal("missing target query accepted")
	}
	if response := request(http.MethodGet, "/api/sources/"+strconv.FormatInt(source, 10)+"/translations?target_id="+history, ""); response.Code != 200 {
		t.Fatal("shared translation query failed")
	}
	repo.pair.Exists = false
	if response := request(http.MethodGet, "/api/sources/"+strconv.FormatInt(source, 10)+"/translations?target_id="+history, ""); response.Code != 200 || strings.TrimSpace(response.Body.String()) != "[]" {
		t.Fatal("missing current text became null or a fake translation")
	}
}
