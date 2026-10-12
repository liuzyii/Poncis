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
	terms []terminology.Term
	reads int
	query terminology.Query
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
func (r *termEntryRepository) Term(context.Context, int64) (terminology.Term, error) {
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
func (r *termEntryRepository) All(context.Context, int64) ([]terminology.Term, error) {
	return r.terms, nil
}
func (r *termEntryRepository) Context(context.Context, int64, int64, int64) (terminology.ContextSnapshot, error) {
	r.reads++
	return terminology.ContextSnapshot{Base: terminology.Base{ID: 1037866200}, Terms: []terminology.Term{}}, nil
}
func (r *termEntryRepository) Within(context.Context, int64, func(terminology.Writer) error) error {
	return errors.New("unexpected mutation")
}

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
		permissions = append(permissions, iam.ReadFile)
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
	repo := &termEntryRepository{terms: []terminology.Term{{ID: foreign, Source: "東京", Target: "东京", CreatedAt: stamp}, {ID: own, Source: "大阪", Target: "大阪", CreatedAt: stamp}}}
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
	group := router.Group("/api", func(c *gin.Context) { c.Set("actor", iam.Account{ID: target}); c.Next() }, a.authorize())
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
	if err := json.Unmarshal(page.Body.Bytes(), &rows); err != nil || len(rows) != 1 || rows[0]["source"] != "東京" || len(rows[0]) != 10 {
		t.Fatal("public term shape changed", err)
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
	if out := request("GET", "/api/projects/"+strconv.FormatInt(own, 10)+"/terms?target_id="+strconv.FormatInt(target, 10)+"&file_id="+strconv.FormatInt(target, 10), ""); out.Code != 403 || repo.reads != before {
		t.Fatal("page text reached reader without file capability")
	}
	grants.readFile = true
	if out := request("GET", "/api/projects/"+strconv.FormatInt(own, 10)+"/terms?target_id="+strconv.FormatInt(target, 10)+"&file_id="+strconv.FormatInt(target, 10), ""); out.Code != 200 || !strings.Contains(out.Body.String(), `"terms":[]`) {
		t.Fatal("empty context serialized as null")
	}
	if out := request("GET", "/api/term-bases/"+strconv.FormatInt(foreign, 10)+"/terms", ""); out.Code != 403 {
		t.Fatal("foreign team reached terms")
	}
	if out := request("POST", "/api/term-bases/"+strconv.FormatInt(own, 10)+"/terms", `{"source":"a","target":"b","expected_version":1}`); out.Code != 400 {
		t.Fatal("create accepted previously invalid update field")
	}
	grants.active = false
	if out := request("GET", "/api/term-bases/"+strconv.FormatInt(own, 10)+"/terms", ""); out.Code != 403 {
		t.Fatal("next request retained revoked grant")
	}
}
