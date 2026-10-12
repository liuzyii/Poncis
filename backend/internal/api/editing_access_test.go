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
	if f.readOnly {
		return biziam.GrantSnapshot{Team: biziam.Grant{Exists: true, Active: true, Permissions: []string{biziam.ReadFile}}}, nil
	}
	return biziam.GrantSnapshot{Direct: biziam.Grant{Exists: true, Active: true, Permissions: []string{biziam.ReadFile, biziam.EditTranslation}}, Team: biziam.Grant{Exists: true, Active: true}}, nil
}

func TestEditingEntryAuthorizesRealScopeOnceAndStopsForeignWrites(t *testing.T) {
	gin.SetMode(gin.ReleaseMode)
	const owned int64 = 2440836320
	const foreign int64 = 2491169177
	const target int64 = 2474391558
	fixture := &entryAccessFixture{allowed: true, ownedSource: owned}
	access, err := biziam.NewAccessService(fixture)
	if err != nil {
		t.Fatal(err)
	}
	repository := &commandRepository{pair: editing.Pair{Source: editing.SourceState{ID: owned, ProjectID: int64(3815190654), TextVersion: 1, CurrentVersion: true}, TargetProjectID: int64(3815190654), TargetID: target}}
	service, err := editing.NewService(repository)
	if err != nil {
		t.Fatal(err)
	}
	a := &API{Dependencies: Dependencies{Editing: service, Access: access}} // Deliberately no legacy DB/IAM dependency for these routes.
	router := gin.New()
	group := router.Group("/api", func(c *gin.Context) {
		c.Set("actor", biziam.Account{ID: 2524724415})
		c.Next()
	}, a.authorize())
	a.registerEditing(group)
	request := func(method string, source int64, body string) *httptest.ResponseRecorder {
		t.Helper()
		recorder := httptest.NewRecorder()
		req := httptest.NewRequest(method, "/api/sources/"+strconv.FormatInt(source, 10)+"/translation", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(recorder, req)
		return recorder
	}
	body := `{"target_id":"` + strconv.FormatInt(target, 10) + `","content":"accepted"}`
	response := request(http.MethodPut, owned, body)
	if response.Code != 200 || fixture.reads != 1 || repository.pair.Current.Version != 1 {
		t.Fatalf("entry authorization did not execute once: %d reads=%d %s", response.Code, fixture.reads, response.Body.String())
	}
	response = request(http.MethodPut, foreign, body)
	if response.Code != 403 || fixture.reads != 2 || repository.pair.Current.Version != 1 {
		t.Fatal("foreign scope reached the writer")
	}
	fixture.allowed = false
	response = request(http.MethodPut, owned, body)
	if response.Code != 403 || fixture.reads != 3 || repository.pair.Current.Version != 1 {
		t.Fatal("next request did not observe revoked membership")
	}
	fixture.allowed = true
	fixture.readOnly = true
	response = request(http.MethodPut, owned, body)
	if response.Code != 403 || fixture.reads != 4 {
		t.Fatal("team file-read permission granted translation editing")
	}
}

func TestEditingRoutesRequireEntryPermissions(t *testing.T) {
	router := gin.New()
	(&API{}).registerEditing(router.Group("/api"))
	if len(router.Routes()) != len(editingPolicies) {
		t.Fatal("editing registration and authorization inventories differ")
	}
	for _, route := range router.Routes() {
		if _, ok := editingPolicies[route.Method+" "+route.Path]; !ok {
			t.Errorf("registered editing route has no entry policy: %s %s", route.Method, route.Path)
		}
	}
	for route, policy := range editingPolicies {
		if policy.permission == "" || policy.resource == "" {
			t.Errorf("migrated route has no entry permission: %s", route)
		}
	}
}
