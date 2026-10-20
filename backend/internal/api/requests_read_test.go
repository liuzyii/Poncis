package api

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/gin-gonic/gin"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/iam"
)

type requestEntryReader struct {
	hostReads    int
	settingReads int
	listReads    int
	viewer       int64
	scope        iam.Scope
}

func (r *requestEntryReader) Host(_ context.Context, scope iam.Scope) (iam.JoinHost, error) {
	r.hostReads++
	return iam.JoinHost{Scope: scope, TeamID: 2734521612, Name: "host"}, nil
}
func (r *requestEntryReader) Settings(_ context.Context, scope iam.Scope) (iam.JoinSettings, error) {
	r.settingReads++
	return iam.JoinSettings{Scope: scope, Policy: "closed"}, nil
}
func (r *requestEntryReader) Inbox(_ context.Context, viewer int64, page biz.Page) ([]iam.MembershipRequest, error) {
	r.listReads++
	r.viewer = viewer
	return []iam.MembershipRequest{{ID: 2440836320, Kind: "application", Scope: iam.Scope{Kind: "team", ID: 2734521612}, UserID: viewer, CreatedBy: viewer}, {ID: 2491169177}}, nil
}
func (r *requestEntryReader) ScopeRequests(_ context.Context, scope iam.Scope, page biz.Page) ([]iam.MembershipRequest, error) {
	r.listReads++
	r.scope = scope
	return []iam.MembershipRequest{}, nil
}
func (r *requestEntryReader) Request(context.Context, int64) (iam.MembershipRequest, error) {
	return iam.MembershipRequest{}, nil
}

type requestEntryAccess struct {
	active bool
	read   bool
	manage bool
	grants int
}

func (r *requestEntryAccess) Resolve(_ context.Context, resource iam.Resource) (iam.Scope, error) {
	kind := "team"
	if resource.Kind == iam.ResourceProject {
		kind = "project"
	}
	return iam.Scope{Kind: kind, ID: resource.ID}, nil
}
func (r *requestEntryAccess) Grants(context.Context, int64, iam.Scope) (iam.GrantSnapshot, error) {
	r.grants++
	permissions := []string{}
	if r.read {
		permissions = append(permissions, iam.ReadProject, iam.ReadPage)
	}
	if r.manage {
		permissions = append(permissions, iam.ManageMembers, iam.ManageProject)
	}
	grant := iam.Grant{Exists: true, Active: r.active, Permissions: permissions, Level: 400}
	return iam.GrantSnapshot{Direct: grant, Team: grant}, nil
}

func TestRequestReadsHTTPKeepsTeamPreviewAndOwnInbox(t *testing.T) {
	gin.SetMode(gin.ReleaseMode)
	const host int64 = 2440836320
	const viewer int64 = 2524724415
	r := &requestEntryReader{}
	service, err := iam.NewRequestService(r)
	if err != nil {
		t.Fatal(err)
	}
	grants := &requestEntryAccess{}
	access, err := iam.NewAccessService(grants)
	if err != nil {
		t.Fatal(err)
	}
	a := &API{Dependencies: Dependencies{Requests: service, Access: access}}
	router := gin.New()
	router.Use(a.security())
	group := router.Group("/api", func(c *gin.Context) { c.Set("actor", iam.Account{ID: viewer}); c.Next() }, a.authorize())
	a.registerRequestReads(group)
	request := func(path string) *httptest.ResponseRecorder {
		t.Helper()
		out := httptest.NewRecorder()
		router.ServeHTTP(out, httptest.NewRequest("GET", path, nil))
		return out
	}
	preview := request("/api/teams/" + strconv.FormatInt(host, 10) + "/join-info")
	var info map[string]any
	if preview.Code != 200 || json.Unmarshal(preview.Body.Bytes(), &info) != nil || len(info) != 4 || grants.grants != 0 || r.hostReads != 1 || r.settingReads != 1 {
		t.Fatal("ordinary preview added authority or reread host", preview.Code, preview.Body.String())
	}
	for _, route := range []string{"join-info", "join-settings", "membership-requests"} {
		if out := request("/api/projects/" + strconv.FormatInt(host, 10) + "/" + route); out.Code != 404 || r.hostReads != 1 || r.settingReads != 1 || grants.grants != 0 {
			t.Fatal("removed project joining route remained available", route, out.Code)
		}
	}
	grants.active = true
	before := r.settingReads
	if settings := request("/api/teams/" + strconv.FormatInt(host, 10) + "/join-settings"); settings.Code != 403 || r.settingReads != before {
		t.Fatal("join settings lost ReadProject gate")
	}
	grants.read = true
	settings := request("/api/teams/" + strconv.FormatInt(host, 10) + "/join-settings")
	var setting map[string]any
	if settings.Code != 200 || json.Unmarshal(settings.Body.Bytes(), &setting) != nil || len(setting) != 3 || setting["version"] != float64(0) || setting["team_id"] != strconv.FormatInt(host, 10) || setting["policy"] != "closed" {
		t.Fatal("default settings protocol changed", settings.Code, settings.Body.String())
	}
	if list := request("/api/teams/" + strconv.FormatInt(host, 10) + "/membership-requests"); list.Code != 403 || r.listReads != 0 {
		t.Fatal("ordinary reader saw management inbox")
	}
	grants.manage = true
	if list := request("/api/teams/" + strconv.FormatInt(host, 10) + "/membership-requests"); list.Code != 200 || r.scope.ID != host || list.Body.String() != "[]" {
		t.Fatal("scoped manager list changed", list.Code, list.Body.String())
	}
	beforeGrants := grants.grants
	inbox := request("/api/me/membership-requests?limit=1&user_id=2524724416")
	var rows []map[string]any
	if inbox.Code != 200 || r.viewer != viewer || grants.grants != beforeGrants || json.Unmarshal(inbox.Body.Bytes(), &rows) != nil || len(rows) != 1 || len(rows[0]) != 15 || rows[0]["role_id"] != nil || rows[0]["decided_at"] != nil || inbox.Header().Get("X-Next-Cursor") != strconv.FormatInt(host, 10) {
		t.Fatal("inbox identity/optional fields/cursor changed", inbox.Code, inbox.Body.String())
	}
}
