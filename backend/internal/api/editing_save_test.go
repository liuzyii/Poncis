package api

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"poncis/backend/internal/biz/editing"
	"poncis/backend/internal/biz/iam"
)

type saveEntryRepository struct {
	*commandRepository
	calls    int
	received editing.SaveCommand
}

func (r *saveEntryRepository) WithinSave(_ context.Context, _ int64, in editing.SaveCommand, _ func(editing.SaveWriter) (editing.SaveResult, error)) (editing.SaveResult, error) {
	r.calls++
	r.received = in
	return editing.SaveResult{Pages: []editing.SavedPage{}}, nil
}

func TestSaveEntryPermissions(t *testing.T) {
	gin.SetMode(gin.ReleaseMode)
	grants := &entryAccessFixture{allowed: true, ownedSource: 3815190654}
	access, _ := iam.NewAccessService(grants)
	repository := &saveEntryRepository{commandRepository: &commandRepository{}}
	service, _ := editing.NewService(repository)
	a := &API{Dependencies: Dependencies{Editing: service, Access: access}}
	router := gin.New()
	group := router.Group("/api", func(c *gin.Context) { c.Set("actor", iam.Account{ID: 2524724415}); c.Next() }, a.authorize())
	a.registerEditing(group)
	request := func(project, body string) int {
		recorder := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/api/projects/"+project+"/edits", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(recorder, req)
		return recorder.Code
	}
	translation := `{"pages":[{"page_id":"18","entries":[{"source_id":"21","translation":{"content":"accepted"}}]}]}`
	if status := request("3815190654", translation); status != 200 || grants.reads != 1 || repository.calls != 1 || repository.received.ProjectID != 3815190654 || repository.received.Pages[0].PageID != 18 || repository.received.Pages[0].Entries[0].Source != nil {
		t.Fatal("translation-only save did not authorize once or changed its scope", status, grants.reads, repository.received)
	}
	source := `{"pages":[{"page_id":"18","entries":[{"source_id":"21","source":{"raw":"denied"},"translation":{"content":"accepted"}}]}]}`
	if status := request("3815190654", source); status != 403 || grants.reads != 2 || repository.calls != 1 {
		t.Fatal("translation permission allowed original modification", status, grants.reads, repository.calls)
	}
	proof := `{"pages":[{"page_id":"18","entries":[{"source_id":"21","proof":{"content":"校对"}}]}]}`
	grants.permissions = []string{iam.ReadPage, iam.EditTranslation}
	if status := request("3815190654", proof); status != 403 || grants.reads != 3 || repository.calls != 1 {
		t.Fatal("translation permission allowed proofreading", status, grants.reads, repository.calls)
	}
	grants.permissions = []string{iam.ReadPage, iam.Select}
	if status := request("3815190654", proof); status != 200 || grants.reads != 4 || repository.calls != 2 || repository.received.Pages[0].Entries[0].Proof == nil {
		t.Fatal("proofreading permission did not reach the atomic writer", status, grants.reads, repository.calls, repository.received)
	}
	grants.permissions = nil
	grants.readOnly = true
	if status := request("3815190654", translation); status != 403 || grants.reads != 5 || repository.calls != 2 {
		t.Fatal("read-only grant reached atomic writer", status, grants.reads, repository.calls)
	}
	grants.readOnly = false
	if status := request("1389469171", translation); status != 403 || grants.reads != 6 || repository.calls != 2 {
		t.Fatal("foreign project reached atomic writer", status, grants.reads, repository.calls)
	}
}

func TestSaveSourceOrderUsesOnlyTheSourceOrderField(t *testing.T) {
	gin.SetMode(gin.ReleaseMode)
	grants := &entryAccessFixture{allowed: true, ownedSource: 3815190654, permissions: []string{iam.ReadPage, iam.EditSource}}
	access, _ := iam.NewAccessService(grants)
	repository := &saveEntryRepository{commandRepository: &commandRepository{}}
	service, _ := editing.NewService(repository)
	a := &API{Dependencies: Dependencies{Editing: service, Access: access}}
	router := gin.New()
	group := router.Group("/api", func(c *gin.Context) { c.Set("actor", iam.Account{ID: 2524724415}); c.Next() }, a.authorize())
	a.registerEditing(group)
	request := func(body string) *httptest.ResponseRecorder {
		response := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/api/projects/3815190654/edits", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(response, req)
		return response
	}
	response := request(`{"pages":[{"page_id":"18","entries":[{"source_id":"21","source":{"order":2}}]}]}`)
	if response.Code != 200 || repository.calls != 1 {
		t.Fatal("source order did not reach its normal save command", response.Code, response.Body.String())
	}
	patch := repository.received.Pages[0].Entries[0].Source
	if patch == nil || patch.Order == nil || *patch.Order != 2 {
		t.Fatal("source order was omitted or renamed in the save command", repository.received)
	}
	response = request(`{"pages":[{"page_id":"18","entries":[{"source_id":"21","source":{"order_key":2}}]}]}`)
	if response.Code != 400 || repository.calls != 1 {
		t.Fatal("retired source order_key was accepted", response.Code, response.Body.String())
	}
}
