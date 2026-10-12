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
	"poncis/backend/internal/biz/project"
)

type projectEntryReader struct {
	reads               int
	query               project.ListQuery
	recent              project.RecentQuery
	work                project.Work
	chapters            []project.Chapter
	statistics          project.Statistics
	statisticsProjectID int64
	statisticsError     error
}

// The team's reading permissions are inherited when no project override exists.
type projectReadAccess struct {
	termEntryAccess
	inherit        bool
	directInactive bool
	teamInactive   bool
}

func (r *projectReadAccess) Grants(ctx context.Context, viewer int64, scope iam.Scope) (iam.GrantSnapshot, error) {
	grants, err := r.termEntryAccess.Grants(ctx, viewer, scope)
	if scope.Kind == "project" && r.inherit {
		grants.Direct = iam.Grant{}
	}
	if scope.Kind == "project" && r.directInactive {
		grants.Direct.Active = false
	}
	if scope.Kind == "project" && r.teamInactive {
		grants.Team.Active = false
	}
	return grants, err
}

func (r *projectEntryReader) Works(_ context.Context, q project.ListQuery) ([]project.Work, error) {
	r.reads++
	r.query = q
	return []project.Work{r.work}, nil
}
func (r *projectEntryReader) Work(context.Context, int64) (project.Work, error) {
	r.reads++
	return r.work, nil
}
func (r *projectEntryReader) Chapters(_ context.Context, q project.ListQuery) ([]project.Chapter, error) {
	r.reads++
	r.query = q
	return r.chapters, nil
}
func (r *projectEntryReader) Chapter(context.Context, int64) (project.Chapter, error) {
	r.reads++
	return r.chapters[0], nil
}
func (r *projectEntryReader) Targets(context.Context, int64) ([]project.Target, error) {
	r.reads++
	return []project.Target{{ID: 845187144, ProjectID: r.chapters[0].ID, LanguageCode: r.work.TargetLanguage, Version: 1}}, nil
}
func (r *projectEntryReader) Recent(_ context.Context, q project.RecentQuery) ([]project.RecentChapter, error) {
	r.reads++
	r.recent = q
	return []project.RecentChapter{{Chapter: r.chapters[0], ProjectSetName: r.work.Name}}, nil
}
func (r *projectEntryReader) Statistics(_ context.Context, projectID int64) (project.Statistics, error) {
	r.reads++
	r.statisticsProjectID = projectID
	return r.statistics, r.statisticsError
}

func TestProjectStatisticsHTTPAuthorizesOnceBeforeReading(t *testing.T) {
	gin.SetMode(gin.ReleaseMode)
	const projectID int64 = 2440836320
	const foreign int64 = 2524724415
	const viewer int64 = 2613114142
	for _, tc := range []struct {
		name                                                                        string
		active, readProject, readFile, inherit, admin, directInactive, teamInactive bool
		id                                                                          int64
		status                                                                      int
	}{
		{name: "project reader", active: true, readProject: true, id: projectID, status: 200},
		{name: "inherited team reader", active: true, readProject: true, inherit: true, id: projectID, status: 200},
		{name: "file reader lacks project permission", active: true, readFile: true, id: projectID, status: 403},
		{name: "inactive membership", readProject: true, id: projectID, status: 403},
		{name: "revoked project override blocks inheritance", active: true, readProject: true, directInactive: true, id: projectID, status: 403},
		{name: "revoked team blocks active project override", active: true, readProject: true, teamInactive: true, id: projectID, status: 403},
		{name: "foreign project", active: true, readProject: true, id: foreign, status: 403},
		{name: "platform admin", admin: true, id: projectID, status: 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reader := &projectEntryReader{statistics: project.Statistics{PageCount: 18, SourceCount: 146,
				TranslatedCount: 140, SelectedCount: 136, SourceCharacters: 1234, TranslationCharacters: 2345,
				StorageBytes: 3 * 1024 * 1024, UnmeasuredAssets: 2}}
			service, err := project.NewService(reader)
			if err != nil {
				t.Fatal(err)
			}
			grants := &projectReadAccess{termEntryAccess: termEntryAccess{active: tc.active,
				readProject: tc.readProject, readFile: tc.readFile, foreign: foreign}, inherit: tc.inherit,
				directInactive: tc.directInactive, teamInactive: tc.teamInactive}
			access, err := iam.NewAccessService(grants)
			if err != nil {
				t.Fatal(err)
			}
			a := &API{Dependencies: Dependencies{Projects: service, Access: access}}
			router := gin.New()
			router.Use(a.security())
			group := router.Group("/api", func(c *gin.Context) {
				c.Set("actor", iam.Account{ID: viewer, Admin: tc.admin})
				c.Next()
			}, a.authorize())
			a.registerProjectReads(group)
			path := "/api/projects/" + strconv.FormatInt(tc.id, 10) + "/statistics?project_id=" + strconv.FormatInt(foreign, 10)
			out := httptest.NewRecorder()
			router.ServeHTTP(out, httptest.NewRequest("GET", path, nil))
			expectedGrants := 1
			if tc.admin {
				expectedGrants = 0
			}
			if out.Code != tc.status || grants.grants != expectedGrants {
				t.Fatalf("status/entry authorization: %d %d %s", out.Code, grants.grants, out.Body.String())
			}
			if tc.status != 200 {
				if reader.reads != 0 {
					t.Fatal("denied statistics reached the reader")
				}
				return
			}
			var payload map[string]int64
			if reader.reads != 1 || reader.statisticsProjectID != tc.id || json.Unmarshal(out.Body.Bytes(), &payload) != nil || len(payload) != 8 {
				t.Fatalf("statistics protocol or trusted project binding: %+v %s", reader, out.Body.String())
			}
			want := map[string]int64{"page_count": 18, "source_count": 146, "translated_count": 140, "selected_count": 136,
				"source_characters": 1234, "translation_characters": 2345, "storage_bytes": 3 * 1024 * 1024, "unmeasured_assets": 2}
			for key, value := range want {
				if payload[key] != value {
					t.Fatalf("%s=%d, want %d", key, payload[key], value)
				}
			}
			reader.statisticsError = &biz.Error{Code: biz.CodeNotFound, Message: "Resource not found"}
			missing := httptest.NewRecorder()
			router.ServeHTTP(missing, httptest.NewRequest("GET", path, nil))
			if missing.Code != 404 || reader.reads != 2 {
				t.Fatal("missing statistics were published as empty success", missing.Code)
			}
		})
	}
}

func TestProjectReadsHTTPUsesEntryPermissionsAndPersonalTeamScope(t *testing.T) {
	gin.SetMode(gin.ReleaseMode)
	const own int64 = 2440836320
	const next int64 = 2491169177
	const foreign int64 = 2524724415
	const viewer int64 = 2613114142
	r := &projectEntryReader{work: project.Work{ID: own, TeamID: own, Name: "work", SourceLanguage: "ja", TargetLanguage: "zh-CN", Version: 1}, chapters: []project.Chapter{{ID: own, ProjectSetID: own, TeamID: own, Name: "chapter", Version: 1}, {ID: next}}}
	service, err := project.NewService(r)
	if err != nil {
		t.Fatal(err)
	}
	grants := &projectReadAccess{termEntryAccess: termEntryAccess{active: true, readProject: true, foreign: foreign}}
	access, err := iam.NewAccessService(grants)
	if err != nil {
		t.Fatal(err)
	}
	a := &API{Dependencies: Dependencies{Projects: service, Access: access}}
	router := gin.New()
	router.Use(a.security())
	group := router.Group("/api", func(c *gin.Context) { c.Set("actor", iam.Account{ID: viewer}); c.Next() }, a.authorize())
	a.registerProjectReads(group)
	request := func(path string) *httptest.ResponseRecorder {
		t.Helper()
		out := httptest.NewRecorder()
		router.ServeHTTP(out, httptest.NewRequest("GET", path, nil))
		return out
	}
	view := request("/api/projects/" + strconv.FormatInt(own, 10))
	var payload map[string]json.RawMessage
	if view.Code != 200 || grants.grants != 1 || json.Unmarshal(view.Body.Bytes(), &payload) != nil || len(payload) != 4 {
		t.Fatalf("chapter detail/single authority: %d %s", view.Code, view.Body.String())
	}
	var chapter map[string]any
	if json.Unmarshal(payload["project"], &chapter) != nil || len(chapter) != 14 || chapter["source_title"] != nil || chapter["term_extract_token"] != nil || chapter["tags"] == nil {
		t.Fatal("private or optional chapter fields changed")
	}
	var targets []map[string]any
	if json.Unmarshal(payload["targets"], &targets) != nil || len(targets) != 1 || len(targets[0]) != 5 || targets[0]["language_code"] != "zh-CN" {
		t.Fatal("target protocol changed")
	}
	view = request("/api/projects?team_id=" + strconv.FormatInt(own, 10) + "&limit=1&user_id=" + strconv.FormatInt(foreign, 10))
	if view.Code != 200 || view.Header().Get("X-Next-Cursor") != strconv.FormatInt(own, 10) || r.query.ViewerID != viewer || r.query.TeamID != own {
		t.Fatal("page or trusted viewer/team binding changed", view.Code, view.Body.String())
	}
	view = request("/api/me/recent-projects?team_id=" + strconv.FormatInt(own, 10) + "&user_id=" + strconv.FormatInt(foreign, 10))
	var recent []map[string]any
	if view.Code != 200 || r.recent.ViewerID != viewer || r.recent.TeamID != own || json.Unmarshal(view.Body.Bytes(), &recent) != nil || len(recent) != 1 || len(recent[0]) != 16 {
		t.Fatal("recent actor/team or flat protocol changed", view.Code, view.Body.String())
	}
	before := r.reads
	if view := request("/api/projects?team_id=" + strconv.FormatInt(foreign, 10)); view.Code != 403 || r.reads != before {
		t.Fatal("foreign explicit team reached reader")
	}
	if view := request("/api/me/recent-projects"); view.Code != 400 || r.reads != before {
		t.Fatal("recent silently invented current team")
	}
	grants.readProject = false
	if view := request("/api/project-sets/" + strconv.FormatInt(own, 10)); view.Code != 403 || r.reads != before {
		t.Fatal("work read lost top-level ReadProject gate")
	}
	// Membership alone remains sufficient to narrow the work list; its predicate lives in data.
	if view := request("/api/project-sets?team_id=" + strconv.FormatInt(own, 10)); view.Code != 200 {
		t.Fatal("work list invented a ReadProject gate")
	}
	grants.readFile = true
	grants.readProject = true
	grants.inherit = true
	view = request("/api/projects/" + strconv.FormatInt(own, 10))
	if view.Code != 200 || json.Unmarshal(view.Body.Bytes(), &payload) != nil || string(payload["permissions"]) != `["project.read","file.read"]` {
		t.Fatal("team reading permissions were not inherited", view.Code, view.Body.String())
	}
}
