package api

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"poncis/backend/internal/biz/iam"
)

func TestProtectedResponseRequiresIdentityAndExplicitPolicy(t *testing.T) {
	gin.SetMode(gin.ReleaseMode)
	for _, test := range []struct {
		name     string
		identity bool
		rule     authorization
		status   int
	}{
		{"missing rule", true, nil, 403},
		{"missing identity", false, signedIn, 401},
		{"denied rule", true, func(*gin.Context) error { return forbidden() }, 403},
		{"approved rule", true, signedIn, 200},
	} {
		t.Run(test.name, func(t *testing.T) {
			a := &API{}
			router := gin.New()
			if test.identity {
				router.Use(func(c *gin.Context) { c.Set("actor", iam.Account{ID: 7}) })
			}
			called := false
			router.GET("/protected", a.respond(200, test.rule, func(*gin.Context) (any, error) { called = true; return "accepted", nil }))
			response := httptest.NewRecorder()
			router.ServeHTTP(response, httptest.NewRequest("GET", "/protected", nil))
			if response.Code != test.status || called != (test.status == 200) {
				t.Fatalf("status %d, business invoked %v", response.Code, called)
			}
		})
	}
}

func TestRegisteredProtectedRoutesRejectMissingIdentityBeforeBusinessCalls(t *testing.T) {
	// Deliberately leave every business dependency absent: a protected route must stop first.
	a := &API{}
	router := gin.New()
	group := router.Group("/api")
	a.registerIdentity(group)
	a.registerTeams(group)
	a.registerManagementReads(group)
	a.registerManagementWrites(group)
	a.registerRequestReads(group)
	a.registerRequestWrites(group)
	a.registerDocuments(group)
	a.registerProjectReads(group)
	a.registerProjectConfig(group)
	a.registerProjectCreation(group)
	a.registerEditing(group)
	a.registerProofs(group)
	a.registerTerminology(group)
	a.registerDeliveryDomain(group)
	a.registerAutomation(group)
	a.registerTasks(group)
	a.registerTextChecks(group)
	for _, route := range router.Routes() {
		t.Run(route.Method+route.Path, func(t *testing.T) {
			path := strings.ReplaceAll(strings.ReplaceAll(route.Path, ":id", "43"), ":recordId", "47")
			response := httptest.NewRecorder()
			router.ServeHTTP(response, httptest.NewRequest(route.Method, path, nil))
			if response.Code != 401 {
				t.Fatalf("protected route returned %d: %s", response.Code, response.Body.String())
			}
		})
	}
}
