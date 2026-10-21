package api

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"poncis/backend/internal/biz/iam"
)

type managementWriteAccess struct {
	allowed  bool
	grants   int
	scope    iam.Scope
	resolved iam.Resource
}

func (r *managementWriteAccess) Resolve(_ context.Context, resource iam.Resource) (iam.Scope, error) {
	r.resolved = resource
	return r.scope, nil
}
func (r *managementWriteAccess) Grants(context.Context, int64, iam.Scope) (iam.GrantSnapshot, error) {
	r.grants++
	return iam.GrantSnapshot{Direct: iam.Grant{Exists: true, Active: r.allowed, Permissions: []string{iam.ManageMembers}, Level: 400}}, nil
}

type managementCommandRepository struct {
	scope       iam.Scope
	calls       int
	deactivated int
	deleted     int
	subject     int64
	roleLevels  map[int64]int
}

func (r *managementCommandRepository) WithinScope(ctx context.Context, scope iam.Scope, run func(iam.ManagementWriter) error) error {
	r.scope = scope
	r.calls++
	return run(&managementCommandWriter{repo: r})
}

type managementCommandWriter struct {
	iam.ManagementWriter
	repo *managementCommandRepository
}

func (w *managementCommandWriter) CreateRole(_ context.Context, draft iam.RoleDraft) (iam.Role, error) {
	return iam.Role{ID: 268382745, Scope: w.repo.scope, Name: draft.Name, Permissions: draft.Permissions, ManagementLevel: draft.ManagementLevel, Version: 1}, nil
}
func (w *managementCommandWriter) Role(_ context.Context, id int64) (iam.Role, error) {
	level := 100
	if value, exists := w.repo.roleLevels[id]; exists {
		level = value
	}
	return iam.Role{ID: id, Scope: w.repo.scope, Name: "regular", Version: 1, ManagementLevel: level}, nil
}
func (w *managementCommandWriter) Member(_ context.Context, userID int64) (*iam.Membership, error) {
	w.repo.subject = userID
	return &iam.Membership{ID: 719708611, UserID: userID, RoleID: 611419262, Scope: w.repo.scope, Active: true, Version: 1}, nil
}
func (w *managementCommandWriter) RoleInUse(context.Context, int64) (bool, error) { return false, nil }
func (w *managementCommandWriter) DeleteRole(context.Context, iam.Role) error {
	w.repo.deleted++
	return nil
}
func (w *managementCommandWriter) OwnsChapter(context.Context, int64) (bool, error) {
	return false, nil
}
func (w *managementCommandWriter) StoreMember(_ context.Context, userID, roleID int64, active bool, current *iam.Membership) (iam.Membership, error) {
	if current == nil || current.UserID != userID || current.RoleID != roleID || active {
		panic("leave must revoke its current membership")
	}
	w.repo.deactivated++
	return iam.Membership{ID: current.ID, UserID: userID, RoleID: roleID, Scope: current.Scope, Active: active, Version: current.Version + 1}, nil
}

func TestManagementCommandsHTTPBindsScopeAndKeepsLeaveAvailable(t *testing.T) {
	gin.SetMode(gin.ReleaseMode)
	const host int64 = 2440836320
	const actorID int64 = 2491169177
	const roleID = "2524724415"
	repo := &managementCommandRepository{}
	commands, err := iam.NewCommandService(repo)
	if err != nil {
		t.Fatal(err)
	}
	grants := &managementWriteAccess{allowed: true, scope: iam.Scope{Kind: "team", ID: host}}
	access, err := iam.NewAccessService(grants)
	if err != nil {
		t.Fatal(err)
	}
	a := &API{Dependencies: Dependencies{ManagementCommands: commands, Access: access}}
	router := gin.New()
	group := router.Group("/api", func(c *gin.Context) { c.Set("actor", iam.Account{ID: actorID}); c.Next() })
	a.registerManagementWrites(group)
	request := func(method string, path string, body string) *httptest.ResponseRecorder {
		t.Helper()
		out := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(out, req)
		return out
	}
	created := request("POST", "/api/teams/"+strconv.FormatInt(host, 10)+"/roles", `{"name":"new role","permissions":[],"management_level":100}`)
	var value map[string]any
	if created.Code != 201 || json.Unmarshal(created.Body.Bytes(), &value) != nil || len(value) != 9 || value["team_id"] != strconv.FormatInt(host, 10) || repo.scope.ID != host || grants.grants != 1 {
		t.Fatalf("trusted scope/single authorization/public role: %d %s", created.Code, created.Body.String())
	}
	before := repo.calls
	if out := request("POST", "/api/teams/"+strconv.FormatInt(host, 10)+"/roles", `{"name":"spoof","management_level":100,"team_id":"other"}`); out.Code != 400 || repo.calls != before {
		t.Fatal("request scope spoof reached command")
	}
	if out := request("PUT", "/api/teams/"+strconv.FormatInt(host, 10)+"/members", `{"user_id":"`+strconv.FormatInt(actorID, 10)+`","role_id":"`+roleID+`"}`); out.Code != 400 || repo.calls != before {
		t.Fatal("missing version confused with first membership")
	}
	deleted := request("DELETE", "/api/roles/"+roleID, `{"expected_version":1}`)
	if deleted.Code != 204 || deleted.Body.Len() != 0 || repo.deleted != 1 || grants.resolved.Kind != iam.ResourceRole || repo.scope.ID != host {
		t.Fatal("role deletion changed old protocol or used caller scope", deleted.Code)
	}
	for _, sameLevelRole := range []int64{611419262, 2524724415} {
		repo.roleLevels = map[int64]int{sameLevelRole: 400}
		out := request("PUT", "/api/teams/"+strconv.FormatInt(host, 10)+"/members", `{"user_id":"9","role_id":"`+roleID+`","active":false,"expected_version":1}`)
		if out.Code != 403 || repo.deactivated != 0 {
			t.Fatal("team administrator may not change a same-level member or assign a same-level role", sameLevelRole, out.Code, out.Body.String())
		}
	}
	repo.roleLevels = nil
	grants.allowed = false
	before = repo.calls
	if out := request("POST", "/api/teams/"+strconv.FormatInt(host, 10)+"/roles", `{"name":"denied","management_level":100}`); out.Code != 403 || repo.calls != before {
		t.Fatal("unauthorized create reached storage")
	}
	beforeGrants := grants.grants
	left := request("POST", "/api/teams/"+strconv.FormatInt(host, 10)+"/leave", `{"expected_version":1}`)
	if left.Code != 204 || left.Body.Len() != 0 || grants.grants != beforeGrants || repo.deactivated != 1 || repo.subject != actorID {
		t.Fatal("ordinary member cannot leave without manage privilege or identity spoofed", left.Code, left.Body.String())
	}
}
