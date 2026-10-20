package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/iam"
	"poncis/backend/internal/biz/terminology"
)

type historyEntryRepository struct {
	termEntryRepository
	term         terminology.Term
	revisions    []terminology.Revision
	historyReads int
}

func (r *historyEntryRepository) Term(_ context.Context, id int64) (terminology.Term, error) {
	if id != r.term.ID {
		return terminology.Term{}, &biz.Error{Code: biz.CodeNotFound, Message: "Term not found"}
	}
	return r.term, nil
}

func (r *historyEntryRepository) History(_ context.Context, id int64) ([]terminology.Revision, error) {
	if id != r.term.ID {
		return nil, &biz.Error{Code: biz.CodeNotFound, Message: "Term not found"}
	}
	r.historyReads++
	return r.revisions, nil
}

func TestTermHistoryHTTPKeepsTeamIsolationAndSharedRecordContract(t *testing.T) {
	gin.SetMode(gin.ReleaseMode)
	const own int64 = 1<<54 + 101
	const foreign int64 = 1<<54 + 102
	const revisionID int64 = 1<<54 + 103
	const actorID int64 = 47
	stamp := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	createdBy := actorID
	repo := &historyEntryRepository{
		term: terminology.Term{ID: own},
		revisions: []terminology.Revision{{ID: revisionID, TermBaseID: 1<<54 + 100, Source: "東京", Target: "东京", Tip: "地名", Type: terminology.TypePlace,
			SourceProjectName: "第 40 话", CreatedBy: &createdBy, CreatorName: "stored byline", CreatedAt: stamp}},
	}
	terms, err := terminology.NewService(repo)
	if err != nil {
		t.Fatal(err)
	}
	grants := &termEntryAccess{active: true, foreign: foreign}
	access, err := iam.NewAccessService(grants)
	if err != nil {
		t.Fatal(err)
	}
	a := &API{Dependencies: Dependencies{Terms: terms, Access: access}}
	router := gin.New()
	router.Use(a.security())
	group := router.Group("/api", func(c *gin.Context) {
		c.Set("actor", iam.Account{ID: actorID})
		c.Next()
	}, a.authorize())
	a.registerTerminology(group)
	request := func(id int64) *httptest.ResponseRecorder {
		out := httptest.NewRecorder()
		router.ServeHTTP(out, httptest.NewRequest(http.MethodGet, "/api/terms/"+strconv.FormatInt(id, 10)+"/history", nil))
		return out
	}
	out := request(own)
	if out.Code != http.StatusOK || grants.grants != 1 || repo.historyReads != 1 {
		t.Fatalf("history authorization or read: %d %s", out.Code, out.Body.String())
	}
	var rows []map[string]any
	if err := json.Unmarshal(out.Body.Bytes(), &rows); err != nil || len(rows) != 1 {
		t.Fatal("history response", err)
	}
	want := map[string]any{
		"id": strconv.FormatInt(revisionID, 10), "term_base_id": strconv.FormatInt(1<<54+100, 10),
		"source": "東京", "target": "东京", "tip": "地名", "type": float64(terminology.TypePlace),
		"source_project_name": "第 40 话", "created_by": strconv.FormatInt(actorID, 10),
		"creator_name": "stored byline", "created_at": stamp.Format(time.RFC3339),
	}
	if len(rows[0]) != len(want) {
		t.Fatalf("unexpected public fields: %#v", rows[0])
	}
	for key, value := range want {
		if rows[0][key] != value {
			t.Fatalf("%s = %#v, want %#v", key, rows[0][key], value)
		}
	}
	before := repo.historyReads
	if out := request(foreign); out.Code != http.StatusForbidden || repo.historyReads != before || grants.grants != 2 {
		t.Fatal("foreign team reached history or read roles more than once", out.Code)
	}
	grants.active = false
	if out := request(own); out.Code != http.StatusForbidden || repo.historyReads != before || grants.grants != 3 {
		t.Fatal("revoked member reached history", out.Code)
	}
	grants.active = true
	repo.revisions = nil
	if out := request(own); out.Code != http.StatusOK || out.Body.String() != "[]" {
		t.Fatal("empty history must be []", out.Code, out.Body.String())
	}
	if out := request(own + 9); out.Code != http.StatusNotFound || repo.historyReads != before+1 {
		t.Fatal("missing term answered with empty history", out.Code)
	}
}
