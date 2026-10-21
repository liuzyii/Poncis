package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"poncis/backend/internal/biz/editing"
	biziam "poncis/backend/internal/biz/iam"
)

type entryAccessFixture struct {
	reads       int
	allowed     bool
	readOnly    bool
	permissions []string
	ownedSource int64
}

func (f *entryAccessFixture) Resolve(_ context.Context, resource biziam.Resource) (biziam.Scope, error) {
	project := int64(1389469171)
	if resource.ID == f.ownedSource {
		project = 3815190654
	}
	return biziam.Scope{Kind: "project", ID: project}, nil
}
func (f *entryAccessFixture) Grants(_ context.Context, _ int64, scope biziam.Scope) (biziam.GrantSnapshot, error) {
	f.reads++
	if scope.ID != 3815190654 || !f.allowed {
		return biziam.GrantSnapshot{}, nil
	}
	if f.permissions != nil {
		return biziam.GrantSnapshot{Direct: biziam.Grant{Exists: true, Active: true, Permissions: f.permissions}, Team: biziam.Grant{Exists: true, Active: true}}, nil
	}
	if f.readOnly {
		return biziam.GrantSnapshot{Team: biziam.Grant{Exists: true, Active: true, Permissions: []string{biziam.ReadPage}}}, nil
	}
	return biziam.GrantSnapshot{Direct: biziam.Grant{Exists: true, Active: true, Permissions: []string{biziam.ReadPage, biziam.EditTranslation}}, Team: biziam.Grant{Exists: true, Active: true}}, nil
}

func TestEditingEntryAuthorizesRealScopeOnceAndStopsForeignWrites(t *testing.T) {
	gin.SetMode(gin.ReleaseMode)
	const owned int64 = 2440836320
	const foreign int64 = 2491169177
	fixture := &entryAccessFixture{allowed: true, ownedSource: owned}
	access, err := biziam.NewAccessService(fixture)
	if err != nil {
		t.Fatal(err)
	}
	repository := &commandRepository{
		page:    editing.SourcePage{Source: editing.Source{ID: owned, ProjectID: int64(3815190654)}},
		records: []editing.Translation{{ID: 41, SourceID: owned, Content: "accepted"}},
	}
	service, err := editing.NewService(repository)
	if err != nil {
		t.Fatal(err)
	}
	a := &API{Dependencies: Dependencies{Editing: service, Access: access}} // Deliberately no legacy DB/IAM dependency for these routes.
	router := gin.New()
	group := router.Group("/api", func(c *gin.Context) {
		c.Set("actor", biziam.Account{ID: 2524724415})
		c.Next()
	})
	a.registerEditing(group)
	request := func(source int64) *httptest.ResponseRecorder {
		t.Helper()
		recorder := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/sources/"+strconv.FormatInt(source, 10)+"/translations/41/restore", nil)
		router.ServeHTTP(recorder, req)
		return recorder
	}
	response := request(owned)
	if response.Code != 200 || fixture.reads != 1 || len(repository.records) != 2 || repository.page.Source.Translation.Content != "accepted" {
		t.Fatalf("entry authorization did not execute once: %d reads=%d %s", response.Code, fixture.reads, response.Body.String())
	}
	response = request(foreign)
	if response.Code != 403 || fixture.reads != 2 || len(repository.records) != 2 {
		t.Fatal("foreign scope reached the writer")
	}
	fixture.allowed = false
	response = request(owned)
	if response.Code != 403 || fixture.reads != 3 || len(repository.records) != 2 {
		t.Fatal("next request did not observe revoked membership")
	}
	fixture.allowed = true
	fixture.readOnly = true
	response = request(owned)
	if response.Code != 403 || fixture.reads != 4 {
		t.Fatal("team page-read permission granted translation editing")
	}
}

func TestEditingRoutesRequireEntryPermissions(t *testing.T) {
	fixture := &entryAccessFixture{allowed: true, ownedSource: 43, permissions: []string{}}
	access, err := biziam.NewAccessService(fixture)
	if err != nil {
		t.Fatal(err)
	}
	a := &API{Dependencies: Dependencies{Access: access}}
	router := gin.New()
	group := router.Group("/api", func(c *gin.Context) { c.Set("actor", biziam.Account{ID: 7}) })
	a.registerEditing(group)
	a.registerProofs(group)
	for _, route := range router.Routes() {
		t.Run(route.Method+route.Path, func(t *testing.T) {
			before := fixture.reads
			path := strings.ReplaceAll(strings.ReplaceAll(route.Path, ":id", "43"), ":recordId", "47")
			request := httptest.NewRequest(route.Method, path, strings.NewReader(`{"pages":[]}`))
			request.Header.Set("Content-Type", "application/json")
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			if response.Code != 403 || fixture.reads != before+1 {
				t.Fatalf("unprotected editing endpoint: %d %s", response.Code, response.Body.String())
			}
		})
	}
}
