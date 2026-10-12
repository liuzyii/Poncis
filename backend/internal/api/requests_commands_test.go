package api

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"poncis/backend/internal/biz/iam"
)

type decisionEntryReader struct {
	requestEntryReader
	value    iam.MembershipRequest
	requests int
}

func (r *decisionEntryReader) Request(context.Context, int64) (iam.MembershipRequest, error) {
	r.requests++
	return r.value, nil
}

type requestCommandRepository struct {
	value     iam.MembershipRequest
	scope     iam.Scope
	calls     int
	members   int
	recipient int64
	role      int64
}

func (r *requestCommandRepository) WithinRequest(ctx context.Context, scope iam.Scope, run func(iam.RequestWriter) error) error {
	r.calls++
	r.scope = scope
	return run(&requestCommandWriter{repo: r})
}

type requestCommandWriter struct {
	iam.RequestWriter
	repo *requestCommandRepository
}

func (w *requestCommandWriter) Now() time.Time { return time.Date(2026, 10, 10, 0, 0, 0, 0, time.UTC) }
func (w *requestCommandWriter) Settings(context.Context) (iam.JoinSettings, error) {
	return iam.JoinSettings{Scope: w.repo.scope, Policy: "closed"}, nil
}
func (w *requestCommandWriter) Request(context.Context, int64) (iam.MembershipRequest, error) {
	return w.repo.value, nil
}
func (w *requestCommandWriter) Subject(_ context.Context, id int64) (iam.MembershipSubject, error) {
	return iam.MembershipSubject{ID: id}, nil
}
func (w *requestCommandWriter) Member(context.Context, int64) (*iam.Membership, error) {
	return nil, nil
}
func (w *requestCommandWriter) Role(_ context.Context, id int64) (iam.Role, error) {
	return iam.Role{ID: id, Scope: w.repo.scope, ManagementLevel: 100}, nil
}
func (w *requestCommandWriter) DefaultReaderRole(context.Context) (iam.Role, error) {
	code := "reader"
	return iam.Role{ID: 33, Scope: w.repo.scope, TemplateCode: &code, ManagementLevel: 100, Permissions: []string{iam.ReadProject, iam.ReadFile}}, nil
}
func (w *requestCommandWriter) Grantor(_ context.Context, id int64) (iam.RequestGrantor, error) {
	return iam.RequestGrantor{Subject: iam.MembershipSubject{ID: id}, Admin: true}, nil
}
func (w *requestCommandWriter) StoreMember(_ context.Context, userID int64, roleID int64, _ bool, _ *iam.Membership) (iam.Membership, error) {
	w.repo.members++
	w.repo.recipient = userID
	w.repo.role = roleID
	return iam.Membership{UserID: userID, RoleID: roleID, Scope: w.repo.scope}, nil
}
func (w *requestCommandWriter) Decide(_ context.Context, value iam.MembershipRequest, actor int64, status string, role *int64) (iam.MembershipRequest, error) {
	value.Status = status
	value.Version++
	value.DecidedBy = &actor
	value.RoleID = role
	w.repo.value = value
	return value, nil
}

func TestRequestWritesHTTPUsesDecisionOwnershipAndPreservesReasonCodes(t *testing.T) {
	gin.SetMode(gin.ReleaseMode)
	const reqID int64 = 2440836320
	const host int64 = 2491169177
	const viewer int64 = 2474391558
	const sender int64 = 2524724415
	const role int64 = 2507946796
	storedRole := role
	value := iam.MembershipRequest{ID: reqID, Kind: "invitation", Scope: iam.Scope{Kind: "team", ID: host}, UserID: viewer, CreatedBy: sender, RoleID: &storedRole, Status: "pending", Version: 1, ExpiresAt: time.Date(2026, 10, 24, 0, 0, 0, 0, time.UTC)}
	r := &decisionEntryReader{value: value}
	repo := &requestCommandRepository{value: value}
	reads, err := iam.NewRequestService(r)
	if err != nil {
		t.Fatal(err)
	}
	commands, err := iam.NewRequestCommandService(repo)
	if err != nil {
		t.Fatal(err)
	}
	grants := &requestEntryAccess{}
	access, err := iam.NewAccessService(grants)
	if err != nil {
		t.Fatal(err)
	}
	a := &API{Dependencies: Dependencies{Requests: reads, RequestCommands: commands, Access: access}}
	router := gin.New()
	group := router.Group("/api", func(c *gin.Context) { c.Set("actor", iam.Account{ID: viewer}); c.Next() }, a.authorize())
	a.registerRequestWrites(group)
	request := func(method string, path string, body string) *httptest.ResponseRecorder {
		t.Helper()
		out := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(out, req)
		return out
	}
	accepted := request("POST", "/api/membership-requests/"+strconv.FormatInt(reqID, 10)+"/decision", `{"decision":"accept","expected_version":1,"role_id":"`+strconv.FormatInt(sender, 10)+`"}`)
	var payload map[string]any
	if accepted.Code != 200 || json.Unmarshal(accepted.Body.Bytes(), &payload) != nil || len(payload) != 16 || grants.grants != 0 || r.requests != 1 || repo.scope.ID != host || repo.recipient != viewer || repo.role != role {
		t.Fatal("invite ownership, stored role or entry binding changed", accepted.Code, accepted.Body.String())
	}
	r.value.Kind = "application"
	r.value.CreatedBy = viewer
	r.value.UserID = viewer
	r.value.RoleID = nil
	repo.value = r.value
	before := repo.calls
	self := request("POST", "/api/membership-requests/"+strconv.FormatInt(reqID, 10)+"/decision", `{"decision":"accept","expected_version":1,"role_id":"`+strconv.FormatInt(role, 10)+`"}`)
	var failure struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if self.Code != 409 || json.Unmarshal(self.Body.Bytes(), &failure) != nil || failure.Error.Code != "self_request" || repo.calls != before || grants.grants != 0 {
		t.Fatal("self approval lost semantic reason or reached command", self.Code, self.Body.String())
	}
	r.value.UserID = sender
	r.value.CreatedBy = sender
	repo.value = r.value
	if denied := request("POST", "/api/membership-requests/"+strconv.FormatInt(reqID, 10)+"/decision", `{"decision":"reject","expected_version":1}`); denied.Code != 403 || grants.grants != 1 || repo.calls != before {
		t.Fatal("manager action bypassed single entry authority")
	}
	r.value.UserID = viewer
	r.value.CreatedBy = viewer
	repo.value = r.value
	withdrawn := request("POST", "/api/membership-requests/"+strconv.FormatInt(reqID, 10)+"/decision", `{"decision":"withdraw","expected_version":1}`)
	if withdrawn.Code != 200 || grants.grants != 1 || repo.value.Status != "withdrawn" {
		t.Fatal("creator withdrawal requires management or body decoded twice", withdrawn.Code, withdrawn.Body.String())
	}
	before = repo.calls
	if spoof := request("POST", "/api/teams/"+strconv.FormatInt(host, 10)+"/applications", `{"user_id":"`+strconv.FormatInt(sender, 10)+`"}`); spoof.Code != 400 || repo.calls != before {
		t.Fatal("application ignored unknown request fields", spoof.Code, spoof.Body.String())
	}
	closed := request("POST", "/api/teams/"+strconv.FormatInt(host, 10)+"/applications", `{}`)
	if closed.Code != 409 || json.Unmarshal(closed.Body.Bytes(), &failure) != nil || failure.Error.Code != "join_closed" || grants.grants != 1 {
		t.Fatal("closed application lost reason or added management gate", closed.Code, closed.Body.String())
	}
	before, beforeGrants, beforeReads := repo.calls, grants.grants, r.requests
	for _, route := range []struct{ method, path string }{
		{"PUT", "/api/projects/10/join-settings"},
		{"POST", "/api/projects/10/invitations"},
		{"POST", "/api/projects/10/applications"},
	} {
		out := request(route.method, route.path, `{}`)
		if out.Code != 404 || repo.calls != before || grants.grants != beforeGrants || r.requests != beforeReads {
			t.Fatal("removed project join route reached authorization or storage", route, out.Code)
		}
	}
}

func TestRequestDecisionHTTPDistinguishesManagementAndRecipientActions(t *testing.T) {
	gin.SetMode(gin.ReleaseMode)
	for _, test := range []struct {
		name, kind, decision, extra string
		actor, recipient, creator   int64
		manage                      bool
		status, grants, writes      int
		role                        int64
	}{
		{"inviter cannot reject", "invitation", "reject", "", 1, 2, 1, true, 403, 0, 0, 0},
		{"other manager cannot reject", "invitation", "reject", "", 3, 2, 1, true, 403, 0, 0, 0},
		{"creator cannot withdraw without management", "invitation", "withdraw", "", 1, 2, 1, false, 403, 1, 0, 0},
		{"creator withdraws with management", "invitation", "withdraw", "", 1, 2, 1, true, 200, 1, 0, 0},
		{"other manager withdraws once authorized", "invitation", "withdraw", "", 3, 2, 1, true, 200, 1, 0, 0},
		{"unprivileged third party cannot withdraw", "invitation", "withdraw", "", 3, 2, 1, false, 403, 1, 0, 0},
		{"recipient declines without roles", "invitation", "reject", "", 2, 2, 1, false, 200, 0, 0, 0},
		{"recipient cannot withdraw without management", "invitation", "withdraw", "", 2, 2, 1, false, 403, 1, 0, 0},
		{"creator equals recipient still cannot withdraw as individual", "invitation", "withdraw", "", 2, 2, 2, false, 403, 1, 0, 0},
		{"creator equals recipient can decline", "invitation", "reject", "", 2, 2, 2, false, 200, 0, 0, 0},
		{"application approval assigns reader", "application", "accept", "", 1, 2, 2, true, 200, 1, 1, 33},
		{"application approval rejects supplied role", "application", "accept", `,"role_id":"77"`, 1, 2, 2, true, 400, 1, 0, 0},
		{"manager rejects application", "application", "reject", "", 1, 2, 2, true, 200, 1, 0, 0},
		{"applicant withdraws without roles", "application", "withdraw", "", 2, 2, 2, false, 200, 0, 0, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			value := iam.MembershipRequest{ID: 12, Kind: test.kind, Scope: iam.Scope{Kind: "team", ID: 10}, UserID: test.recipient, CreatedBy: test.creator, Status: "pending", Version: 1, ExpiresAt: time.Date(2026, 10, 24, 0, 0, 0, 0, time.UTC)}
			r := &decisionEntryReader{value: value}
			repo := &requestCommandRepository{value: value}
			reads, err := iam.NewRequestService(r)
			if err != nil {
				t.Fatal(err)
			}
			commands, err := iam.NewRequestCommandService(repo)
			if err != nil {
				t.Fatal(err)
			}
			grants := &requestEntryAccess{active: true, read: true, manage: test.manage}
			access, err := iam.NewAccessService(grants)
			if err != nil {
				t.Fatal(err)
			}
			a := &API{Dependencies: Dependencies{Requests: reads, RequestCommands: commands, Access: access}}
			router := gin.New()
			group := router.Group("/api", func(c *gin.Context) { c.Set("actor", iam.Account{ID: test.actor}); c.Next() }, a.authorize())
			a.registerRequestWrites(group)
			out := httptest.NewRecorder()
			req := httptest.NewRequest("POST", "/api/membership-requests/12/decision", strings.NewReader(`{"decision":"`+test.decision+`","expected_version":1`+test.extra+`}`))
			req.Header.Set("Content-Type", "application/json")
			router.ServeHTTP(out, req)
			if out.Code != test.status || grants.grants != test.grants || r.requests != 1 || repo.members != test.writes || repo.role != test.role {
				t.Fatal("request action or authorization contract changed", out.Code, out.Body.String(), grants.grants, r.requests, repo.members, repo.role)
			}
		})
	}
}
