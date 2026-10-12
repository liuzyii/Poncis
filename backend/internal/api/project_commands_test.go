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
	"poncis/backend/internal/biz/project"
)

type projectCommandAccess struct {
	allowed  bool
	grants   int
	viewer   int64
	resolved iam.Resource
}

func (r *projectCommandAccess) Resolve(_ context.Context, in iam.Resource) (iam.Scope, error) {
	r.resolved = in
	if in.Kind == iam.ResourceTeam || in.Kind == iam.ResourceProjectSet {
		return iam.Scope{Kind: "team", ID: 2537570736}, nil
	}
	return iam.Scope{Kind: "project", ID: 692577099}, nil
}
func (r *projectCommandAccess) Grants(_ context.Context, user int64, _ iam.Scope) (iam.GrantSnapshot, error) {
	r.grants++
	r.viewer = user
	return iam.GrantSnapshot{Direct: iam.Grant{Exists: true, Active: r.allowed, Permissions: []string{iam.CreateProject, iam.ManageProject}}, Team: iam.Grant{Exists: true, Active: r.allowed}}, nil
}

type projectCommandsRepository struct {
	work      project.Work
	chapter   project.Chapter
	target    project.Target
	calls     int
	actorID   int64
	creatorID int64
}

func (r *projectCommandsRepository) WithinWork(_ context.Context, _ int64, run func(project.WorkWriter) error) error {
	r.calls++
	return run(&projectWorkWriter{repo: r})
}
func (r *projectCommandsRepository) WithinChapter(_ context.Context, _ int64, actor int64, run func(project.ChapterWriter) error) error {
	r.calls++
	r.actorID = actor
	return run(&projectChapterWriter{repo: r})
}
func (r *projectCommandsRepository) WithinTarget(_ context.Context, _ int64, actor int64, run func(project.TargetWriter) error) error {
	r.calls++
	r.actorID = actor
	return run(&projectTargetWriter{repo: r})
}
func (r *projectCommandsRepository) TargetForChapter(context.Context, int64) (project.Target, error) {
	r.calls++
	return r.target, nil
}
func (r *projectCommandsRepository) CreateWork(_ context.Context, in project.WorkDraft) (project.Work, error) {
	r.calls++
	r.work.Name = in.Name
	return r.work, nil
}
func (r *projectCommandsRepository) WithinCreation(_ context.Context, _ int64, actor int64, run func(project.CreationWriter) error) error {
	r.calls++
	r.actorID = actor
	return run(&projectCreationWriter{repo: r})
}

type projectWorkWriter struct {
	project.WorkWriter
	repo *projectCommandsRepository
}

func (w *projectWorkWriter) Work() project.Work                       { return w.repo.work }
func (w *projectWorkWriter) HasContent(context.Context) (bool, error) { return false, nil }
func (w *projectWorkWriter) Store(_ context.Context, in project.Work) (project.Work, error) {
	in.Version++
	w.repo.work = in
	return in, nil
}

type projectChapterWriter struct {
	project.ChapterWriter
	repo *projectCommandsRepository
}

func (w *projectChapterWriter) Chapter() project.Chapter { return w.repo.chapter }
func (w *projectChapterWriter) Store(_ context.Context, in project.Chapter, _ bool) (project.Chapter, error) {
	in.Version++
	w.repo.chapter = in
	return in, nil
}
func (w *projectChapterWriter) Notify(context.Context, int64, string) error { return nil }

type projectTargetWriter struct {
	project.TargetWriter
	repo *projectCommandsRepository
}

func (w *projectTargetWriter) Target() project.Target { return w.repo.target }
func (w *projectTargetWriter) Store(_ context.Context, in project.Target) (project.Target, error) {
	in.Version++
	w.repo.target = in
	return in, nil
}
func (w *projectTargetWriter) Notify(context.Context, int64, string) error { return nil }

type projectCreationWriter struct {
	project.CreationWriter
	repo *projectCommandsRepository
}

func (w *projectCreationWriter) Work() project.Work { return w.repo.work }
func (w *projectCreationWriter) Create(_ context.Context, in project.ChapterDraft) (project.Chapter, error) {
	w.repo.chapter.Name = in.Name
	w.repo.chapter.Tags = in.Tags
	return w.repo.chapter, nil
}
func (w *projectCreationWriter) InitializeCreator(_ context.Context, _ int64, actor int64) error {
	w.repo.creatorID = actor
	return nil
}
func (w *projectCreationWriter) Notify(context.Context, int64) error { return nil }

func TestCompleteProjectWriteHTTP(t *testing.T) {
	const actorID int64 = 2621605926
	const teamID int64 = 2537570736
	const workID int64 = 2554348355
	const chapterID int64 = 692577099
	const targetID int64 = 675799480
	repo := &projectCommandsRepository{work: project.Work{ID: workID, TeamID: teamID, Name: "work", SourceLanguage: "ja", TargetLanguage: "zh-CN", Version: 1}, chapter: project.Chapter{ID: chapterID, ProjectSetID: workID, TeamID: teamID, Name: "chapter", SourceLanguage: "ja", Status: "active", Version: 1}, target: project.Target{ID: targetID, ProjectID: chapterID, LanguageCode: "zh-CN", Version: 1}}
	grants := &projectCommandAccess{allowed: true}
	access, _ := iam.NewAccessService(grants)
	config, _ := project.NewConfigService(repo)
	creation, _ := project.NewCreationService(repo)
	a := &API{Dependencies: Dependencies{Access: access, ProjectConfig: config, ProjectCreation: creation}}
	gin.SetMode(gin.ReleaseMode)
	engine := gin.New()
	g := engine.Group("/api", func(c *gin.Context) { c.Set("actor", iam.Account{ID: actorID}); c.Next() }, a.authorize())
	a.registerProjectConfig(g)
	a.registerProjectCreation(g)
	cases := []struct {
		method   string
		path     string
		body     string
		status   int
		keys     int
		resource iam.ResourceKind
	}{
		{"POST", "/project-sets", `{"team_id":"` + strconv.FormatInt(teamID, 10) + `","name":"new work","source_language":"ja","target_language":"zh-CN"}`, 201, 7, iam.ResourceTeam},
		{"POST", "/projects", `{"team_id":"` + strconv.FormatInt(teamID, 10) + `","project_set_id":"` + strconv.FormatInt(workID, 10) + `","name":"new chapter","source_language":"ja"}`, 201, 14, iam.ResourceProjectSet},
		{"PATCH", "/project-sets/" + strconv.FormatInt(workID, 10), `{"name":"edited work","expected_version":1}`, 200, 7, iam.ResourceProjectSet},
		{"PATCH", "/projects/" + strconv.FormatInt(chapterID, 10), `{"name":"edited chapter","expected_version":1}`, 200, 14, iam.ResourceProject},
		{"PATCH", "/targets/" + strconv.FormatInt(targetID, 10), `{"description":"notes","expected_version":1}`, 200, 5, iam.ResourceTarget},
		{"POST", "/projects/" + strconv.FormatInt(chapterID, 10) + "/targets", `{"language_code":"ZH-cn","description":"ignored"}`, 201, 5, iam.ResourceProject},
	}
	request := func(method string, path string, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/api"+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		engine.ServeHTTP(response, req)
		return response
	}
	for _, tc := range cases {
		t.Run(tc.method+tc.path, func(t *testing.T) {
			before := grants.grants
			result := request(tc.method, tc.path, tc.body)
			if result.Code != tc.status {
				t.Fatalf("%d %s", result.Code, result.Body.String())
			}
			var body map[string]json.RawMessage
			if json.Unmarshal(result.Body.Bytes(), &body) != nil || len(body) != tc.keys {
				t.Fatal("public DTO shape", result.Body.String())
			}
			if grants.grants != before+1 || grants.viewer != actorID || grants.resolved.Kind != tc.resource {
				t.Fatal("entry did not authorize actual owner once", grants)
			}
		})
	}
	if repo.actorID != actorID || repo.creatorID != actorID || repo.target.Description != "notes" {
		t.Fatal("server identity/compatibility description", repo)
	}
	before := repo.calls
	if result := request("PATCH", "/projects/"+strconv.FormatInt(chapterID, 10), `{"hidden":true,"expected_version":2}`); result.Code != 400 {
		t.Fatal("removed hidden field was accepted", result.Code)
	}
	if result := request("PATCH", "/projects/"+strconv.FormatInt(chapterID, 10), `{"name":"bad"}`); result.Code != 400 {
		t.Fatal("omitted version accepted", result.Code)
	}
	if result := request("POST", "/projects", `{"team_id":"`+strconv.FormatInt(teamID, 10)+`","project_set_id":"`+strconv.FormatInt(workID, 10)+`","name":"bad","source_language":"ja","actor_id":"spoof"}`); result.Code != 400 {
		t.Fatal("client identity field accepted", result.Code)
	}
	grants.allowed = false
	if result := request("PATCH", "/projects/"+strconv.FormatInt(chapterID, 10), `{"name":"forbidden","expected_version":2}`); result.Code != 403 {
		t.Fatal("unauthorized mutation", result.Code)
	}
	if repo.calls != before {
		t.Fatal("invalid/unauthorized request reached storage")
	}
}

func TestProjectDescriptionLimitAtCreationAndEdit(t *testing.T) {
	for _, operation := range []string{"create", "edit"} {
		for _, size := range []int{10000, 10001} {
			t.Run(operation+"/"+strconv.Itoa(size), func(t *testing.T) {
				repo := &projectCommandsRepository{
					work:    project.Work{ID: 2, TeamID: 1, Name: "work", SourceLanguage: "ja", TargetLanguage: "zh-CN", Version: 1},
					chapter: project.Chapter{ID: 3, TeamID: 1, ProjectSetID: 2, Name: "chapter", Description: "original", SourceLanguage: "ja", Status: "active", Version: 1},
				}
				grants := &projectCommandAccess{allowed: true}
				access, _ := iam.NewAccessService(grants)
				config, _ := project.NewConfigService(repo)
				creation, _ := project.NewCreationService(repo)
				a := &API{Dependencies: Dependencies{Access: access, ProjectConfig: config, ProjectCreation: creation}}
				gin.SetMode(gin.ReleaseMode)
				engine := gin.New()
				group := engine.Group("/api", func(c *gin.Context) { c.Set("actor", iam.Account{ID: 4}); c.Next() }, a.authorize())
				a.registerProjectConfig(group)
				a.registerProjectCreation(group)
				method, path, wantStatus := "PATCH", "/api/projects/3", 200
				body := map[string]any{"description": strings.Repeat("a", size), "expected_version": 1}
				if operation == "create" {
					method, path, wantStatus = "POST", "/api/projects", 201
					body = map[string]any{"team_id": "1", "project_set_id": "2", "name": "chapter", "description": strings.Repeat("a", size), "source_language": "ja"}
				}
				if size > 10000 {
					wantStatus = 400
				}
				raw, err := json.Marshal(body)
				if err != nil {
					t.Fatal(err)
				}
				request := httptest.NewRequest(method, path, strings.NewReader(string(raw)))
				request.Header.Set("Content-Type", "application/json")
				response := httptest.NewRecorder()
				engine.ServeHTTP(response, request)
				if response.Code != wantStatus || grants.grants != 1 {
					t.Fatalf("description boundary failed: status=%d grants=%d body=%s", response.Code, grants.grants, response.Body.String())
				}
				if size > 10000 && (repo.chapter.Description != "original" || repo.chapter.Version != 1 || repo.creatorID != 0) {
					t.Fatal("oversized description changed project state", repo.chapter, repo.creatorID)
				}
			})
		}
	}
}
