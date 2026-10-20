package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"poncis/backend/internal/biz/iam"
	"poncis/backend/internal/biz/terminology"
)

type termEntryRepository struct {
	terms   []terminology.Term
	term    terminology.Term
	reads   int
	query   terminology.Query
	writer  terminology.Writer
	actorID int64
}

func (r *termEntryRepository) Bases(context.Context, terminology.BaseQuery) ([]terminology.Base, error) {
	return []terminology.Base{}, nil
}
func (r *termEntryRepository) BaseForSet(context.Context, int64) (terminology.Base, error) {
	return terminology.Base{ID: 1037866200}, nil
}
func (r *termEntryRepository) Base(context.Context, int64) (terminology.Base, error) {
	return terminology.Base{ID: 1037866200}, nil
}
func (r *termEntryRepository) Term(_ context.Context, id int64) (terminology.Term, error) {
	if r.term.ID != 0 && r.term.ID == id {
		return r.term, nil
	}
	return terminology.Term{}, errors.New("unused mutation")
}
func (r *termEntryRepository) History(context.Context, int64) ([]terminology.Revision, error) {
	return nil, errors.New("unused history")
}
func (r *termEntryRepository) Terms(_ context.Context, _ int64, q terminology.Query) ([]terminology.Term, error) {
	r.reads++
	r.query = q
	return r.terms, nil
}
func (r *termEntryRepository) Context(context.Context, int64) (terminology.TermContext, error) {
	r.reads++
	return terminology.TermContext{Base: terminology.Base{ID: 1037866200}, Terms: []terminology.Term{}}, nil
}
func (r *termEntryRepository) Within(ctx context.Context, _ int64, actorID int64, run func(terminology.Writer) error) error {
	if r.writer == nil {
		return errors.New("unexpected mutation")
	}
	r.actorID = actorID
	if w, ok := r.writer.(*termCreateWriter); ok {
		w.actorID = actorID
	}
	if w, ok := r.writer.(*termEditWriter); ok {
		w.actorID = actorID
	}
	return run(r.writer)
}

type termCreateWriter struct {
	terminology.Writer
	projectID int64
	writes    int
	actorID   int64
}

func (w *termCreateWriter) All(context.Context) ([]terminology.Term, error) { return nil, nil }
func (w *termCreateWriter) SourceProjectName(_ context.Context, id int64) (string, error) {
	w.projectID = id
	return "第 40 话", nil
}
func (w *termCreateWriter) Add(_ context.Context, draft terminology.Draft, creator, projectName string) (terminology.Term, error) {
	w.writes++
	createdBy := w.actorID
	return terminology.Term{ID: 1, CreatedBy: &createdBy, CreatorName: creator, CreatedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), Source: draft.Source, Target: draft.Target, Tip: draft.Tip, Type: draft.Type, SourceProjectName: projectName}, nil
}
func (*termCreateWriter) Touch(context.Context) error { return nil }

type termEditWriter struct {
	terminology.Writer
	actorID int64
	current terminology.Term
	removed bool
}

func (w *termEditWriter) All(context.Context) ([]terminology.Term, error) {
	return []terminology.Term{w.current}, nil
}
func (w *termEditWriter) Term(context.Context, int64) (terminology.Term, error) {
	return w.current, nil
}
func (w *termEditWriter) Store(_ context.Context, value terminology.Term) (terminology.Term, error) {
	value.ID++
	value.CreatedBy = &w.actorID
	return value, nil
}
func (w *termEditWriter) Remove(context.Context, terminology.Term) error {
	w.removed = true
	return nil
}
func (*termEditWriter) Touch(context.Context) error { return nil }

type termEntryAccess struct {
	grants      int
	active      bool
	readProject bool
	readFile    bool
	foreign     int64
}

func (r *termEntryAccess) Resolve(_ context.Context, resource iam.Resource) (iam.Scope, error) {
	kind := "team"
	if resource.Kind == iam.ResourceProject {
		kind = "project"
	}
	scope := int64(2769661887)
	if resource.ID == r.foreign {
		scope = 1389469171
	}
	return iam.Scope{Kind: kind, ID: scope}, nil
}
func (r *termEntryAccess) Grants(_ context.Context, _ int64, scope iam.Scope) (iam.GrantSnapshot, error) {
	r.grants++
	permissions := []string{}
	if r.readProject {
		permissions = append(permissions, iam.ReadProject)
	}
	if r.readFile {
		permissions = append(permissions, iam.ReadPage)
	}
	grant := iam.Grant{Exists: true, Active: r.active && scope.ID == int64(2769661887), Permissions: permissions}
	return iam.GrantSnapshot{Direct: grant, Team: grant}, nil
}

func TestTerminologyHTTPUsesEntryPolicyAndStablePublicCursor(t *testing.T) {
	gin.SetMode(gin.ReleaseMode)
	const own int64 = 2440836320
	const foreign int64 = 2491169177
	const target int64 = 2474391558
	stamp := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	creator := target
	repo := &termEntryRepository{terms: []terminology.Term{{ID: foreign, Source: "東京", Target: "东京", Type: terminology.TypePlace, CreatedBy: &creator, CreatorName: "stored byline", CreatedAt: stamp, SourceProjectName: "第 40 话"}, {ID: own, Source: "大阪", Target: "大阪", Type: terminology.TypePlace, CreatedBy: &creator, CreatorName: "stored byline", CreatedAt: stamp}}}
	terms, err := terminology.NewService(repo)
	if err != nil {
		t.Fatal(err)
	}
	grants := &termEntryAccess{active: true, readProject: true, foreign: foreign}
	access, err := iam.NewAccessService(grants)
	if err != nil {
		t.Fatal(err)
	}
	a := &API{Dependencies: Dependencies{Terms: terms, Access: access}} // New endpoints must work without legacy DB/IAM.
	router := gin.New()
	router.Use(a.security())
	group := router.Group("/api", func(c *gin.Context) { c.Set("actor", iam.Account{ID: target, Name: "term editor"}); c.Next() }, a.authorize())
	a.registerTerminology(group)
	request := func(method string, path string, body string) *httptest.ResponseRecorder {
		t.Helper()
		out := httptest.NewRecorder()
		in := httptest.NewRequest(method, path, strings.NewReader(body))
		in.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(out, in)
		return out
	}
	page := request("GET", "/api/term-bases/"+strconv.FormatInt(own, 10)+"/terms?limit=1", "")
	if page.Code != 200 || page.Header().Get("X-Next-Cursor") == "" || grants.grants != 1 {
		t.Fatalf("page or authorization: %d %s", page.Code, page.Body.String())
	}
	var rows []map[string]any
	if err := json.Unmarshal(page.Body.Bytes(), &rows); err != nil || len(rows) != 1 || rows[0]["source"] != "東京" || rows[0]["type"] != float64(terminology.TypePlace) || rows[0]["source_project_name"] != "第 40 话" || rows[0]["created_by"] != strconv.FormatInt(target, 10) || rows[0]["creator_name"] != "stored byline" || rows[0]["created_at"] != stamp.Format(time.RFC3339) || len(rows[0]) != 10 {
		t.Fatal("public term shape changed", err, rows)
	}
	if _, ok := rows[0]["version"]; ok {
		t.Fatal("public term still exposes a removed version")
	}
	if next := request("GET", "/api/term-bases/"+strconv.FormatInt(own, 10)+"/terms?limit=1&after="+url.QueryEscape(page.Header().Get("X-Next-Cursor")), ""); next.Code != 200 || repo.query.After == nil || repo.query.After.ID != foreign || !repo.query.After.CreatedAt.Equal(stamp) {
		t.Fatal("published cursor did not bind the last returned term", next.Code, next.Body.String(), repo.query)
	}
	if out := request("GET", "/api/term-bases/"+strconv.FormatInt(own, 10)+"/terms?after=garbage", ""); out.Code != 400 {
		t.Fatal("invalid cursor accepted")
	}
	grants.readProject = false
	if out := request("GET", "/api/project-sets/"+strconv.FormatInt(own, 10)+"/term-base", ""); out.Code != 403 {
		t.Fatal("work entry lost existing ReadProject capability")
	}
	if out := request("GET", "/api/term-bases/"+strconv.FormatInt(own, 10)+"/terms", ""); out.Code != 200 {
		t.Fatal("ordinary base member acquired an unnecessary edit requirement")
	}
	before := repo.reads
	if out := request("GET", "/api/projects/"+strconv.FormatInt(own, 10)+"/terms?page_id="+strconv.FormatInt(target, 10), ""); out.Code != 403 || repo.reads != before {
		t.Fatal("page text reached reader without file capability")
	}
	grants.readFile = true
	if out := request("GET", "/api/projects/"+strconv.FormatInt(own, 10)+"/terms?page_id="+strconv.FormatInt(target, 10), ""); out.Code != 200 || !strings.Contains(out.Body.String(), `"terms":[]`) {
		t.Fatal("empty context serialized as null")
	}
	if out := request("GET", "/api/term-bases/"+strconv.FormatInt(foreign, 10)+"/terms", ""); out.Code != 403 {
		t.Fatal("foreign team reached terms")
	}
	if out := request("POST", "/api/term-bases/"+strconv.FormatInt(own, 10)+"/terms", `{"source":"a","target":"b","expected_version":1}`); out.Code != 400 {
		t.Fatal("create accepted a removed update field")
	}
	writer := &termCreateWriter{}
	repo.writer = writer
	for _, body := range []string{
		`{"source":"a","source_project_id":2}`,
		`{"source":"a","source_project_id":"0"}`,
		`{"source":"a","source_project_id":"-1"}`,
		`{"source":"a","source_project_name":"invented"}`,
	} {
		if out := request("POST", "/api/term-bases/"+strconv.FormatInt(own, 10)+"/terms", body); out.Code != 400 || writer.writes != 0 {
			t.Fatal("invalid creation provenance reached the service", out.Code, out.Body.String())
		}
	}
	if out := request("POST", "/api/term-bases/"+strconv.FormatInt(own, 10)+"/terms", `{"source":"a","target":"b","type":7}`); out.Code != 400 || writer.writes != 0 {
		t.Fatal("unknown term type reached storage", out.Code)
	}
	created := request("POST", "/api/term-bases/"+strconv.FormatInt(own, 10)+"/terms", `{"source":"a","target":"b","type":999,"source_project_id":"9007199254740993"}`)
	if created.Code != 201 || writer.projectID != 9007199254740993 || writer.writes != 1 || !strings.Contains(created.Body.String(), `"source_project_name":"第 40 话"`) || !strings.Contains(created.Body.String(), `"created_by":"`+strconv.FormatInt(target, 10)+`"`) || !strings.Contains(created.Body.String(), `"creator_name":"term editor"`) {
		t.Fatal("creation did not resolve its exact decimal source chapter or real actor", created.Code, created.Body.String(), writer)
	}
	if edited := request("PATCH", "/api/terms/"+strconv.FormatInt(own, 10), `{"source":"a","expected_version":1,"source_project_id":"2"}`); edited.Code != 400 {
		t.Fatal("editing accepted removed version or creation source fields", edited.Code, edited.Body.String())
	}
	repo.term = terminology.Term{ID: own, TermBaseID: own, Source: "a", Target: "b", Type: 999, CreatedBy: &creator, CreatorName: "term editor", CreatedAt: stamp}
	editWriter := &termEditWriter{current: repo.term}
	repo.writer = editWriter
	if out := request("PATCH", "/api/terms/"+strconv.FormatInt(own, 10), `{"source":"a","target":"c","tip":"","type":999}`); out.Code != 200 || !strings.Contains(out.Body.String(), `"target":"c"`) {
		t.Fatal("versionless append rejected", out.Code, out.Body.String())
	}
	if out := request("DELETE", "/api/terms/"+strconv.FormatInt(own, 10), ""); out.Code != 200 || !editWriter.removed {
		t.Fatal("versionless delete rejected", out.Code, out.Body.String())
	}
	grants.active = false
	if out := request("GET", "/api/term-bases/"+strconv.FormatInt(own, 10)+"/terms", ""); out.Code != 403 {
		t.Fatal("next request retained revoked grant")
	}
}
