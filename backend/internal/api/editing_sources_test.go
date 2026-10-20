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

func TestSavedTranslationListKeepsThePublicContract(t *testing.T) {
	gin.SetMode(gin.ReleaseMode)
	const source int64 = 2440836320
	const translation int64 = 2491169177
	const account int64 = 2524724415
	author := int64(1216469057)
	repo := &commandRepository{
		page: editing.SourcePage{Source: editing.Source{ID: source, ProjectID: 4106060478, PageID: 2170419830, Raw: "original", Requirement: "required"}, Kind: "image"},
		pair: editing.Pair{Source: editing.SourceState{ID: source, ProjectID: 4106060478, PageID: 2170419830}, Exists: true,
			Current: editing.Translation{ID: translation, SourceID: source, Content: "translation", CreatedBy: &author}},
		records: []editing.Translation{
			{ID: translation, SourceID: source, Content: "translation", CreatedBy: &author},
			{ID: translation - 1, SourceID: source, Content: "older translation", CreatedBy: &author},
		},
	}
	service, err := editing.NewService(repo)
	if err != nil {
		t.Fatal(err)
	}
	a := &API{Dependencies: Dependencies{Editing: service}}
	router := gin.New()
	group := router.Group("/api", func(c *gin.Context) { c.Set("actor", iam.Account{ID: account}); c.Next() })
	a.registerEditing(group)
	request := func(method string, path string) *httptest.ResponseRecorder {
		t.Helper()
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(method, path, nil))
		return recorder
	}
	// The normal frontend save is POST /projects/:id/edits. These retired single-entry reads and
	// writes had no production consumer, so their handlers are gone.
	for _, retired := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/sources/" + strconv.FormatInt(source, 10)},
		{http.MethodPatch, "/api/sources/" + strconv.FormatInt(source, 10)},
		{http.MethodPut, "/api/sources/" + strconv.FormatInt(source, 10) + "/translation"},
		{http.MethodGet, "/api/translations/" + strconv.FormatInt(translation, 10)},
		{http.MethodPatch, "/api/translations/" + strconv.FormatInt(translation, 10)},
		{http.MethodGet, "/api/sources/" + strconv.FormatInt(source, 10) + "/proof"},
		{http.MethodPut, "/api/sources/" + strconv.FormatInt(source, 10) + "/proof"},
		{http.MethodGet, "/api/proofs/" + strconv.FormatInt(translation, 10)},
		{http.MethodGet, "/api/translations/" + strconv.FormatInt(translation, 10) + "/history"},
		{http.MethodPost, "/api/translations/" + strconv.FormatInt(translation, 10) + "/restore"},
		{http.MethodGet, "/api/proofs/" + strconv.FormatInt(translation, 10) + "/history"},
		{http.MethodPost, "/api/proofs/" + strconv.FormatInt(translation, 10) + "/restore"},
		{http.MethodGet, "/api/sources/" + strconv.FormatInt(source, 10) + "/history"},
		{http.MethodGet, "/api/translations/" + strconv.FormatInt(translation, 10) + "/selection"},
		{http.MethodGet, "/api/sources/" + strconv.FormatInt(source, 10) + "/translation/confirm"},
	} {
		if response := request(retired.method, retired.path); response.Code != 404 {
			t.Fatalf("removed route remained registered: %s %s %d", retired.method, retired.path, response.Code)
		}
	}
	response := request(http.MethodGet, "/api/sources/"+strconv.FormatInt(source, 10)+"/translations")
	if response.Code != 200 {
		t.Fatalf("saved-record query failed: %d %s", response.Code, response.Body.String())
	}
	var records []map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &records); err != nil || len(records) != 2 || records[0]["content"] != "translation" {
		t.Fatalf("saved records lost their order or content: %s", response.Body.String())
	}
	repo.pair.Exists = false
	repo.records = nil
	if response := request(http.MethodGet, "/api/sources/"+strconv.FormatInt(source, 10)+"/translations"); response.Code != 200 || strings.TrimSpace(response.Body.String()) != "[]" {
		t.Fatal("missing saved texts became null or a fake translation")
	}
}

func TestProofRoutesAppendRetainedRecords(t *testing.T) {
	gin.SetMode(gin.ReleaseMode)
	const source int64 = 2440836321
	const proofID int64 = 99
	const project int64 = 4106060478
	const account int64 = 2524724415
	author := int64(77)
	repo := &commandRepository{
		page:  editing.SourcePage{Source: editing.Source{ID: source, ProjectID: project, PageID: 1, Raw: "original", Requirement: "required"}, Kind: "image"},
		proof: editing.ProofPair{Source: editing.SourceState{ID: source, ProjectID: project}, Exists: true, Current: editing.Proof{ID: proofID, ProjectID: project, SourceID: source, Content: "old proof", CreatedBy: &author}},
		proofs: []editing.Proof{
			{ID: proofID, ProjectID: project, SourceID: source, Content: "old proof", CreatedBy: &author},
			{ID: 98, ProjectID: project, SourceID: source, Content: "earlier proof", CreatedBy: &author},
		},
	}
	service, err := editing.NewService(repo)
	if err != nil {
		t.Fatal(err)
	}
	a := &API{Dependencies: Dependencies{Editing: service}}
	router := gin.New()
	group := router.Group("/api", func(c *gin.Context) { c.Set("actor", iam.Account{ID: account}); c.Next() })
	a.registerProofs(group)
	request := func(method string, path string) *httptest.ResponseRecorder {
		t.Helper()
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(method, path, nil))
		return recorder
	}
	for _, retired := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/sources/" + strconv.FormatInt(source, 10) + "/proof"},
		{http.MethodPut, "/api/sources/" + strconv.FormatInt(source, 10) + "/proof"},
		{http.MethodGet, "/api/proofs/" + strconv.FormatInt(proofID, 10)},
		{http.MethodGet, "/api/proofs/" + strconv.FormatInt(proofID, 10) + "/history"},
		{http.MethodPost, "/api/proofs/" + strconv.FormatInt(proofID, 10) + "/restore"},
	} {
		if response := request(retired.method, retired.path); response.Code != 404 {
			t.Fatalf("removed proof route remained registered: %s %s %d", retired.method, retired.path, response.Code)
		}
	}
	response := request(http.MethodGet, "/api/sources/"+strconv.FormatInt(source, 10)+"/proofs")
	if response.Code != 200 || !strings.Contains(response.Body.String(), "old proof") || !strings.Contains(response.Body.String(), "earlier proof") {
		t.Fatalf("retained proof records were not listed: %d %s", response.Code, response.Body.String())
	}
	response = request(http.MethodPost, "/api/sources/"+strconv.FormatInt(source, 10)+"/proofs/98/restore")
	if response.Code != 200 {
		t.Fatalf("proof restore failed: %d %s", response.Code, response.Body.String())
	}
	var saved map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &saved); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"id", "project_id", "source_id", "content", "created_by", "creator_name", "created_at"} {
		if _, ok := saved[field]; !ok {
			t.Fatalf("missing saved-proof JSON field %s", field)
		}
	}
	for _, removed := range []string{"contributor_id", "updated_by", "updated_at", "proof_id", "editor_name", "occurred_at", "recorded_at"} {
		if _, ok := saved[removed]; ok {
			t.Fatalf("removed proof field exposed: %s", removed)
		}
	}
	if saved["project_id"] != strconv.FormatInt(project, 10) || saved["content"] != "earlier proof" || saved["created_by"] != strconv.FormatInt(account, 10) {
		t.Fatal("proof identity or attribution changed", saved)
	}
	if len(repo.proofs) != 3 || repo.proofs[0].Content != "earlier proof" || repo.proofs[0].CreatedBy == nil || *repo.proofs[0].CreatedBy != account {
		t.Fatalf("proof restore must append a newly attributed record: %+v", repo.proofs)
	}
	if response := request(http.MethodPost, "/api/sources/"+strconv.FormatInt(source, 10)+"/proofs/0/restore"); response.Code != 400 {
		t.Fatal("missing record id accepted for proof restore")
	}
	if response := request(http.MethodPost, "/api/sources/"+strconv.FormatInt(source, 10)+"/proofs/777777/restore"); response.Code != 404 {
		t.Fatalf("unknown proof record accepted: %d %s", response.Code, response.Body.String())
	}
}
