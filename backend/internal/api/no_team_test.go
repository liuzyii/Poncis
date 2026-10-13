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
	"golang.org/x/time/rate"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/delivery"
	"poncis/backend/internal/biz/iam"
	"poncis/backend/internal/biz/project"
)

const noTeamAccountID int64 = 51

type noTeamIdentity struct {
	*identityEntryFixture
	createdAccount iam.NewAccount
}

func (r *noTeamIdentity) CreateAccount(_ context.Context, input iam.NewAccount) (iam.Account, error) {
	r.created++
	r.createdAccount = input
	return iam.Account{ID: noTeamAccountID, Name: input.Name, Email: input.Email, Admin: input.Admin}, nil
}

type noTeamAccess struct {
	resolves, grants int
	actorID          int64
}

func (r *noTeamAccess) Resolve(_ context.Context, resource iam.Resource) (iam.Scope, error) {
	r.resolves++
	kind := "project"
	if resource.Kind == iam.ResourceTeam || resource.Kind == iam.ResourceProjectSet || resource.Kind == iam.ResourceTermBase || resource.Kind == iam.ResourceTerm {
		kind = "team"
	}
	return iam.Scope{Kind: kind, ID: resource.ID}, nil
}
func (r *noTeamAccess) Grants(_ context.Context, actorID int64, _ iam.Scope) (iam.GrantSnapshot, error) {
	r.grants++
	r.actorID = actorID
	return iam.GrantSnapshot{}, nil
}

type noTeamRepository struct {
	iam.TeamRepository
	query     iam.TeamQuery
	viewer    int64
	selected  int64
	admin     bool
	creator   int64
	templates []iam.RoleTemplate
}

func (r *noTeamRepository) Teams(_ context.Context, query iam.TeamQuery) ([]iam.Team, error) {
	r.query = query
	return nil, nil
}
func (r *noTeamRepository) CurrentTeam(_ context.Context, viewer, selected int64, admin bool) (iam.Team, error) {
	r.viewer, r.selected, r.admin = viewer, selected, admin
	return iam.Team{}, &biz.Error{Code: biz.CodeNotFound, Message: "No current team"}
}
func (r *noTeamRepository) CreateTeam(_ context.Context, creator int64, draft iam.TeamDraft, templates []iam.RoleTemplate) (iam.Team, error) {
	r.creator, r.templates = creator, templates
	return iam.Team{ID: 91, Name: draft.Name, Description: draft.Description, Version: 1}, nil
}

type noTeamProjectReader struct {
	project.Reader
	query project.ListQuery
	reads int
}

func (r *noTeamProjectReader) Works(_ context.Context, query project.ListQuery) ([]project.Work, error) {
	r.query, r.reads = query, r.reads+1
	return nil, nil
}
func (r *noTeamProjectReader) Chapters(_ context.Context, query project.ListQuery) ([]project.Chapter, error) {
	r.query, r.reads = query, r.reads+1
	return nil, nil
}

type noTeamRequestReader struct {
	requestEntryReader
	commands *noTeamRequestCommands
}

func (r *noTeamRequestReader) Settings(_ context.Context, scope iam.Scope) (iam.JoinSettings, error) {
	return iam.JoinSettings{Scope: scope, Policy: r.commands.policy}, nil
}
func (r *noTeamRequestReader) Inbox(_ context.Context, viewer int64, _ biz.Page) ([]iam.MembershipRequest, error) {
	r.viewer = viewer
	if r.commands.value.ID == 0 || r.commands.value.UserID != viewer {
		return nil, nil
	}
	return []iam.MembershipRequest{r.commands.value}, nil
}
func (r *noTeamRequestReader) Request(context.Context, int64) (iam.MembershipRequest, error) {
	return r.commands.value, nil
}

type noTeamRequestCommands struct {
	requestCommandRepository
	policy string
}

func (r *noTeamRequestCommands) WithinRequest(ctx context.Context, scope iam.Scope, run func(iam.RequestWriter) error) error {
	r.calls++
	r.scope = scope
	return run(&noTeamRequestWriter{requestCommandWriter: &requestCommandWriter{repo: &r.requestCommandRepository}, commands: r})
}

type noTeamRequestWriter struct {
	*requestCommandWriter
	commands *noTeamRequestCommands
}

func (w *noTeamRequestWriter) Settings(context.Context) (iam.JoinSettings, error) {
	return iam.JoinSettings{Scope: w.commands.scope, Policy: w.commands.policy}, nil
}
func (w *noTeamRequestWriter) Create(_ context.Context, kind string, userID, creatorID int64, role *int64) (iam.MembershipRequest, error) {
	w.commands.value = iam.MembershipRequest{ID: 12, Kind: kind, Scope: w.commands.scope, UserID: userID, CreatedBy: creatorID, RoleID: role, Status: "pending", Version: 1, ExpiresAt: w.Now().Add(14 * 24 * time.Hour)}
	return w.commands.value, nil
}

type noTeamHTTP struct {
	router   *gin.Engine
	identity *noTeamIdentity
	teams    *noTeamRepository
	projects *noTeamProjectReader
	access   *noTeamAccess
	reader   *noTeamRequestReader
	requests *noTeamRequestCommands
	exports  *exportAPIRepository
}

func newNoTeamHTTP(t *testing.T) *noTeamHTTP {
	t.Helper()
	gin.SetMode(gin.ReleaseMode)
	f := &noTeamHTTP{
		identity: &noTeamIdentity{identityEntryFixture: &identityEntryFixture{value: iam.Credentials{Account: iam.Account{ID: noTeamAccountID, Name: "新账号", Email: "new@example.test"}, Hash: "private-hash:old-password-123", Scheme: iam.PasswordPBKDF2SHA256}}},
		teams:    &noTeamRepository{}, projects: &noTeamProjectReader{}, access: &noTeamAccess{},
		requests: &noTeamRequestCommands{policy: "approval"},
		exports:  &exportAPIRepository{record: delivery.ExportRecord{Task: delivery.ExportTask{ID: 13, ProjectID: 31, CreatedBy: 52}}, asset: delivery.Asset{ID: 14, ProjectID: new(int64(31)), Purpose: "export"}},
	}
	f.reader = &noTeamRequestReader{commands: f.requests}
	identity, err := iam.NewIdentityService(f.identity, entryPasswordCodec{}, entrySessionCodec{})
	if err != nil {
		t.Fatal(err)
	}
	teams, err := iam.NewTeamService(f.teams)
	if err != nil {
		t.Fatal(err)
	}
	access, err := iam.NewAccessService(f.access)
	if err != nil {
		t.Fatal(err)
	}
	projects, err := project.NewService(f.projects)
	if err != nil {
		t.Fatal(err)
	}
	reader, err := iam.NewRequestService(f.reader)
	if err != nil {
		t.Fatal(err)
	}
	commands, err := iam.NewRequestCommandService(f.requests)
	if err != nil {
		t.Fatal(err)
	}
	exports, err := delivery.NewExportService(f.exports, nil, unusedExportBuffer, delivery.AssetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	assets, err := delivery.NewAssetService(f.exports, nil, delivery.AssetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	a := &API{Dependencies: Dependencies{Identity: identity, Teams: teams, Access: access, Projects: projects, Requests: reader, RequestCommands: commands, DeliveryExports: exports, DeliveryAssets: assets}, loginLimiter: rate.NewLimiter(20, 40), loginSlots: make(chan struct{}, 8)}
	f.router = gin.New()
	a.Engine = f.router
	f.router.Use(a.security())
	f.router.POST("/api/auth/login", a.respond(200, a.login))
	g := f.router.Group("/api", a.authenticate(), a.authorize())
	a.registerIdentity(g)
	a.registerTeams(g)
	a.registerRequestReads(g)
	a.registerRequestWrites(g)
	a.registerProjectReads(g)
	a.registerProjectCreation(g)
	a.registerManagementReads(g)
	a.registerManagementWrites(g)
	a.registerDocuments(g)
	a.registerEditing(g)
	a.registerTerminology(g)
	a.registerDeliveryDomain(g)
	a.registerEvents()
	return f
}

func (f *noTeamHTTP) call(method, path, body string, authenticated bool) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	if authenticated {
		request.Header.Set("Authorization", "Bearer "+strings.Repeat("t", 43))
	}
	out := httptest.NewRecorder()
	f.router.ServeHTTP(out, request)
	return out
}

func TestNoTeamAccountCanLoginAndManageItsOwnAccount(t *testing.T) {
	f := newNoTeamHTTP(t)
	out := f.call("POST", "/api/auth/login", `{"email":"new@example.test","password":"old-password-123"}`, false)
	var response struct {
		User  accountResponse `json:"user"`
		Token string          `json:"token"`
	}
	if out.Code != 200 || json.Unmarshal(out.Body.Bytes(), &response) != nil || response.User.ID != noTeamAccountID || response.User.Admin || len(response.Token) != 43 {
		t.Fatal("teamless account cannot sign in", out.Code, out.Body.String())
	}
	for _, tc := range []struct{ path, expected string }{
		{"/api/teams?user_id=52", "[]"}, {"/api/me/team", "null"}, {"/api/me/team?team_id=91", "null"},
		{"/api/me/membership-requests?user_id=52", "[]"}, {"/api/project-sets?user_id=52", "[]"}, {"/api/projects?user_id=52", "[]"},
	} {
		out := f.call("GET", tc.path, "", true)
		if out.Code != 200 || out.Body.String() != tc.expected || out.Header().Get("X-Next-Cursor") != "" {
			t.Fatal("empty account protocol", tc.path, out.Code, out.Body.String())
		}
	}
	if f.teams.query.ViewerID != noTeamAccountID || f.teams.query.AllTeams || f.teams.viewer != noTeamAccountID || f.teams.selected != 91 || f.teams.admin || f.reader.viewer != noTeamAccountID || f.projects.query.ViewerID != noTeamAccountID || f.projects.query.Admin || f.projects.query.TeamID != 0 {
		t.Fatal("client supplied another viewer or invented team", f.teams, f.reader, f.projects.query)
	}
	out = f.call("GET", "/api/me", "", true)
	if out.Code != 200 || strings.Contains(out.Body.String(), "private-") || !strings.Contains(out.Body.String(), `"id":"51"`) {
		t.Fatal("own public identity unavailable", out.Code, out.Body.String())
	}
	if out := f.call("PATCH", "/api/me", `{"name":"我的名字"}`, true); out.Code != 200 || f.identity.value.Account.Name != "我的名字" {
		t.Fatal("teamless profile edit denied", out.Code, out.Body.String())
	}
	if out := f.call("POST", "/api/me/password", `{"current_password":"old-password-123","password":"new-password-123"}`, true); out.Code != 204 || f.identity.value.Hash != "private-hash:new-password-123" {
		t.Fatal("teamless password edit denied", out.Code, out.Body.String())
	}
	if f.access.grants != 0 || f.access.resolves != 0 {
		t.Fatal("personal identity acquired a team authorization requirement", f.access)
	}
	if out := f.call("GET", "/api/me", "", false); out.Code != 401 {
		t.Fatal("anonymous personal identity was accepted", out.Code)
	}
	if out := f.call("GET", "/api/teams/91/join-info", "", false); out.Code != 401 {
		t.Fatal("anonymous account viewed the joining target", out.Code)
	}
	if out := f.call("POST", "/api/auth/register", `{}`, false); out.Code != 404 {
		t.Fatal("unexpected public registration endpoint", out.Code)
	}
}

func TestNoTeamAccountCreationReturnsOrdinaryIdentityWithoutATeam(t *testing.T) {
	f := newNoTeamHTTP(t)
	f.identity.value.Account = iam.Account{ID: 1, Name: "站点管理员", Email: "admin@example.test", Admin: true}
	out := f.call("POST", "/api/users", `{"name":"新账号","email":"new@example.test","password":"old-password-123"}`, true)
	var account accountResponse
	if out.Code != 201 || json.Unmarshal(out.Body.Bytes(), &account) != nil || account.ID != noTeamAccountID || account.Admin || account.Disabled || account.IsPlaceholder || f.identity.created != 1 {
		t.Fatal("administrative creation did not produce an ordinary account", out.Code, out.Body.String())
	}
	if f.teams.creator != 0 || f.requests.members != 0 || f.access.grants != 0 || f.identity.createdAccount.PasswordHash != "private-hash:old-password-123" || strings.Contains(out.Body.String(), "private-") {
		t.Fatal("account creation acquired team authority or leaked credentials", out.Body.String())
	}
	f.identity.value = iam.Credentials{Account: iam.Account{ID: account.ID, Name: account.Name, Email: account.Email}, Hash: f.identity.createdAccount.PasswordHash, Scheme: iam.PasswordPBKDF2SHA256}
	out = f.call("POST", "/api/auth/login", `{"email":"new@example.test","password":"old-password-123"}`, false)
	if out.Code != 200 || !strings.Contains(out.Body.String(), `"admin":false`) {
		t.Fatal("new account could not sign in before joining", out.Code, out.Body.String())
	}
	if out := f.call("GET", "/api/teams", "", true); out.Code != 200 || out.Body.String() != "[]" || f.teams.query.AllTeams {
		t.Fatal("new account inherited administrator team visibility", out.Code, out.Body.String(), f.teams.query)
	}
	if out := f.call("GET", "/api/me/team", "", true); out.Code != 200 || out.Body.String() != "null" {
		t.Fatal("new account invented a default team", out.Code, out.Body.String())
	}
}

func TestNoTeamAccountCanApplyAndHandleItsOwnInvitation(t *testing.T) {
	f := newNoTeamHTTP(t)
	if out := f.call("GET", "/api/teams/91/join-info", "", true); out.Code != 200 || !strings.Contains(out.Body.String(), `"policy":"approval"`) {
		t.Fatal("join preview requires preexisting membership", out.Code, out.Body.String())
	}
	if out := f.call("POST", "/api/teams/91/applications", `{}`, true); out.Code != 201 || f.requests.value.UserID != noTeamAccountID || f.requests.value.CreatedBy != noTeamAccountID || f.requests.members != 0 || f.requests.value.RoleID != nil {
		t.Fatal("application cannot be made before joining", out.Code, out.Body.String())
	}
	if out := f.call("GET", "/api/me/membership-requests?user_id=52", "", true); out.Code != 200 || !strings.Contains(out.Body.String(), `"user_id":"51"`) || f.reader.viewer != noTeamAccountID {
		t.Fatal("own application inbox failed", out.Code, out.Body.String())
	}
	before := f.requests.calls
	if out := f.call("POST", "/api/membership-requests/12/decision", `{"decision":"accept","expected_version":1}`, true); out.Code != 409 || !strings.Contains(out.Body.String(), `"code":"self_request"`) || f.requests.calls != before {
		t.Fatal("applicant approved itself", out.Code, out.Body.String())
	}
	if out := f.call("POST", "/api/membership-requests/12/decision", `{"decision":"withdraw","expected_version":1}`, true); out.Code != 200 || f.requests.value.Status != "withdrawn" || f.requests.members != 0 {
		t.Fatal("applicant cannot withdraw without membership", out.Code, out.Body.String())
	}
	f.requests.policy = "closed"
	if out := f.call("POST", "/api/teams/91/applications", `{}`, true); out.Code != 409 || !strings.Contains(out.Body.String(), `"code":"join_closed"`) {
		t.Fatal("closed host accepted an application", out.Code, out.Body.String())
	}
	if f.access.grants != 0 {
		t.Fatal("personal requests reread nonexistent roles", f.access)
	}
	before = f.requests.calls
	for _, body := range []string{`{"user_id":"52"}`, `{"role_id":"77"}`} {
		if out := f.call("POST", "/api/teams/91/applications", body, true); out.Code != 400 || f.requests.calls != before {
			t.Fatal("applicant supplied another subject or role", out.Code, out.Body.String())
		}
	}
	for _, decision := range []string{"accept", "reject"} {
		t.Run(decision, func(t *testing.T) {
			f := newNoTeamHTTP(t)
			storedRole := int64(77)
			f.requests.value = iam.MembershipRequest{ID: 12, Kind: "invitation", Scope: iam.Scope{Kind: "team", ID: 91}, UserID: noTeamAccountID, CreatedBy: 52, RoleID: &storedRole, Status: "pending", Version: 1, ExpiresAt: time.Date(2026, 10, 24, 0, 0, 0, 0, time.UTC)}
			out := f.call("POST", "/api/membership-requests/12/decision", `{"decision":"`+decision+`","expected_version":1,"role_id":"99"}`, true)
			if out.Code != 200 || f.access.grants != 0 || f.access.resolves != 0 {
				t.Fatal("invitee needs an existing team role", out.Code, out.Body.String(), f.access)
			}
			if decision == "accept" && (f.requests.members != 1 || f.requests.recipient != noTeamAccountID || f.requests.role != storedRole || f.requests.value.Status != "accepted") {
				t.Fatal("invitee changed the assigned role or joined another account", f.requests)
			}
			if decision == "reject" && (f.requests.members != 0 || f.requests.value.Status != "rejected") {
				t.Fatal("declining invitation created membership", f.requests)
			}
		})
	}
}

func TestNoTeamAccountCannotActOnAnotherTeamOrProject(t *testing.T) {
	for _, tc := range []struct{ method, path, body string }{
		{"GET", "/api/users", ""}, {"POST", "/api/users", `{"name":"spoof","email":"spoof@example.test","password":"long-password-123","admin":true}`},
		{"PATCH", "/api/users/52", `{"admin":true}`}, {"GET", "/api/teams/91", ""}, {"PATCH", "/api/teams/91", `{"name":"spoof","expected_version":1}`},
		{"GET", "/api/teams/91/access", ""}, {"GET", "/api/teams/91/members", ""}, {"GET", "/api/teams/91/roles", ""},
		{"GET", "/api/teams/91/join-settings", ""}, {"GET", "/api/teams/91/membership-requests", ""},
		{"PUT", "/api/teams/91/join-settings", `{"policy":"approval","expected_version":0}`}, {"POST", "/api/teams/91/invitations", `{"account":"52","role_id":"77"}`},
		{"GET", "/api/projects?team_id=91", ""}, {"GET", "/api/project-sets?team_id=91", ""}, {"GET", "/api/me/recent-projects?team_id=91", ""},
		{"GET", "/api/project-sets/21", ""}, {"GET", "/api/projects/31", ""}, {"GET", "/api/projects/31/statistics", ""},
		{"GET", "/api/projects/31/targets", ""}, {"GET", "/api/projects/31/members", ""}, {"GET", "/api/projects/31/access", ""},
		{"GET", "/api/projects/31/files", ""}, {"POST", "/api/projects/31/files", `{}`}, {"GET", "/api/projects/31/progress?target_id=61", ""},
		{"GET", "/api/files/71", ""}, {"PATCH", "/api/files/71", `{}`}, {"DELETE", "/api/files/71", ""},
		{"GET", "/api/sources/72", ""}, {"PATCH", "/api/sources/72", `{}`}, {"PUT", "/api/sources/72/translation", `{}`},
		{"GET", "/api/translations/73", ""}, {"PATCH", "/api/translations/73", `{}`}, {"PUT", "/api/translations/73/selection", `{}`},
		{"POST", "/api/project-sets", `{"team_id":"91","name":"spoof","source_language":"ja","target_language":"zh-CN"}`},
		{"POST", "/api/projects", `{"team_id":"91","project_set_id":"21","name":"spoof","source_language":"ja"}`},
		{"GET", "/api/projects/31/exports", ""}, {"POST", "/api/projects/31/exports", `{}`},
		{"GET", "/api/exports/13", ""}, {"GET", "/api/exports/13/snapshot", ""}, {"POST", "/api/exports/13/cancel", `{}`}, {"DELETE", "/api/exports/13", ""},
		{"GET", "/api/assets/14", ""}, {"GET", "/api/assets/14/access?variant=download", ""},
		{"GET", "/api/term-bases?team_id=91", ""}, {"GET", "/api/project-sets/21/term-base", ""},
		{"GET", "/ws?project_id=31", ""},
	} {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			f := newNoTeamHTTP(t)
			out := f.call(tc.method, tc.path, tc.body, true)
			if out.Code != 403 || f.projects.reads != 0 || f.exports.listCalls != 0 || f.exports.transactions != 0 || f.requests.calls != 0 || f.identity.created != 0 {
				t.Fatal("teamless account reached protected business handler", out.Code, out.Body.String())
			}
			if !strings.HasPrefix(tc.path, "/api/users") && (f.access.grants != 1 || f.access.actorID != noTeamAccountID) {
				t.Fatal("protected action did not authorize the caller once", f.access)
			}
		})
	}
	for _, tc := range []struct {
		recipient int64
		decision  string
		status    int
	}{
		{52, "accept", 403}, {52, "reject", 403}, {noTeamAccountID, "withdraw", 403},
	} {
		f := newNoTeamHTTP(t)
		f.requests.value = iam.MembershipRequest{ID: 12, Kind: "invitation", Scope: iam.Scope{Kind: "team", ID: 91}, UserID: tc.recipient, CreatedBy: noTeamAccountID, Status: "pending", Version: 1}
		out := f.call("POST", "/api/membership-requests/12/decision", `{"decision":"`+tc.decision+`","expected_version":1}`, true)
		if out.Code != tc.status || f.requests.calls != 0 || f.requests.members != 0 {
			t.Fatal("unrelated recipient or unprivileged sender decided invitation", out.Code, out.Body.String())
		}
	}
}

func TestNoTeamAccountCanCreateItsOwnTeamWithoutForgingTheCreator(t *testing.T) {
	f := newNoTeamHTTP(t)
	out := f.call("POST", "/api/teams", `{"name":"我的团队","description":"新团队"}`, true)
	if out.Code != 201 || f.teams.creator != noTeamAccountID || f.access.grants != 0 || len(f.teams.templates) != 6 || !strings.Contains(out.Body.String(), `"id":"91"`) {
		t.Fatal("teamless account cannot create its own team", out.Code, out.Body.String(), f.teams)
	}
	creator := false
	for _, role := range f.teams.templates {
		if role.Code == "creator" {
			creator = role.Level == 500
		}
	}
	if !creator {
		t.Fatal("team creation omitted its initialization creator template")
	}
	f.teams.creator = 0
	for _, extra := range []string{`"created_by":"52"`, `"admin":true`, `"user_id":"52"`} {
		out := f.call("POST", "/api/teams", `{"name":"spoof",`+extra+`}`, true)
		if out.Code != 400 || f.teams.creator != 0 {
			t.Fatal("team creator was taken from request", extra, out.Code)
		}
	}
	if out := f.call("POST", "/api/teams", `{"name":"anonymous"}`, false); out.Code != 401 {
		t.Fatal("anonymous caller created a team", out.Code)
	}
	if out := f.call("POST", "/api/auth/logout", "", true); out.Code != 204 {
		t.Fatal("teamless account cannot log out", strconv.Itoa(out.Code))
	}
}
