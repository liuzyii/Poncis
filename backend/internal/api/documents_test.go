package api

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/editing"
	"poncis/backend/internal/biz/iam"
)

type documentAccess struct {
	resource   iam.Resource
	resolves   int
	grants     int
	permission string
	allowed    bool
}

type documentRepository struct {
	editing.DocumentRepository
	page         editing.Page
	asset        editing.AssetReference
	sources      map[int64]editing.Source
	transactions int
	sourceWrites int
	deleted      bool
}

type documentWriter struct {
	editing.DocumentWriter
	repository *documentRepository
	deleted    bool
	stored     *editing.Page
	sources    map[int64]editing.Source
}

func (r *documentRepository) Page(context.Context, int64) (editing.Page, error) {
	if r.deleted {
		return editing.Page{}, &biz.Error{Code: biz.CodeNotFound, Message: "Page does not exist"}
	}
	return r.page, nil
}

func (r *documentRepository) WithinDocument(ctx context.Context, _ int64, run func(editing.DocumentWriter) error) error {
	r.transactions++
	w := &documentWriter{repository: r, sources: map[int64]editing.Source{}}
	for id, source := range r.sources {
		w.sources[id] = source
	}
	if err := run(w); err != nil {
		return err
	}
	r.deleted = w.deleted
	r.sources = w.sources
	if w.stored != nil {
		r.page = *w.stored
	}
	return nil
}

func (w *documentWriter) LockChapter(context.Context, int64) (bool, error) { return false, nil }
func (w *documentWriter) LockPageState(context.Context, int64) (editing.PageState, error) {
	return editing.PageState{Page: w.repository.page}, nil
}
func (w *documentWriter) LockPage(context.Context, int64) (editing.PageState, error) {
	return editing.PageState{Page: w.repository.page}, nil
}
func (w *documentWriter) DeletePage(context.Context, editing.Page) error {
	w.deleted = true
	return nil
}
func (w *documentWriter) Notify(context.Context, int64, int64, string) error { return nil }
func (w *documentWriter) StorePage(_ context.Context, in editing.Page) (editing.Page, error) {
	w.stored = &in
	return in, nil
}
func (w *documentWriter) Asset(_ context.Context, projectID, assetID int64) (editing.AssetReference, error) {
	asset := w.repository.asset
	if asset.ProjectID != projectID || asset.ID != assetID {
		return editing.AssetReference{}, &biz.Error{Code: biz.CodeNotFound, Message: "Asset not found"}
	}
	return asset, nil
}
func (w *documentWriter) ReplacePageAsset(_ context.Context, page editing.PageState, asset editing.AssetReference) (editing.Page, error) {
	next := page.Page
	next.AssetID = new(asset.ID)
	next.Name = asset.Name
	w.stored = &next
	return next, nil
}
func (w *documentWriter) PageSources(context.Context, int64) ([]editing.Source, error) {
	values := []editing.Source{}
	for _, source := range w.sources {
		values = append(values, source)
	}
	return values, nil
}
func (w *documentWriter) LoadSource(_ context.Context, id int64) (editing.SourcePage, error) {
	return editing.SourcePage{Source: w.sources[id], Kind: "image"}, nil
}
func (w *documentWriter) StoreSource(_ context.Context, value editing.Source) (editing.Source, error) {
	w.repository.sourceWrites++
	w.sources[value.ID] = value
	return value, nil
}
func (w *documentWriter) CreateSource(_ context.Context, _ editing.PageState, value editing.Source) (editing.Source, error) {
	value.ID = 1
	for id := range w.sources {
		if value.ID <= id {
			value.ID = id + 1
		}
	}
	w.repository.sourceWrites++
	w.sources[value.ID] = value
	return value, nil
}
func (w *documentWriter) SetSourceOrder(_ context.Context, _ int64, ids []int64) error {
	for index, id := range ids {
		value := w.sources[id]
		value.Order = int64(index + 1)
		w.sources[id] = value
	}
	return nil
}
func (w *documentWriter) DeleteSource(_ context.Context, value editing.Source) error {
	w.repository.sourceWrites++
	delete(w.sources, value.ID)
	return nil
}

func documentWriteRouter(t *testing.T, allowed bool) (*gin.Engine, *documentRepository, *documentAccess) {
	t.Helper()
	gin.SetMode(gin.ReleaseMode)
	repository := &documentRepository{
		page:    editing.Page{ID: 11, ProjectID: 2, Name: "page.jpg", DisplayName: "page", Kind: "image", AssetID: new(int64(9))},
		asset:   editing.AssetReference{ID: 7, ProjectID: 2, Name: "replacement.png", Status: "ready", AccessState: "open", Purpose: "source_image"},
		sources: map[int64]editing.Source{31: {ID: 31, ProjectID: 2, PageID: 11, Order: 1, Raw: "保留的原文", Requirement: "required"}},
	}
	documents, err := editing.NewDocumentService(repository)
	if err != nil {
		t.Fatal(err)
	}
	policy := &documentAccess{allowed: allowed, permission: iam.EditPage}
	access, err := iam.NewAccessService(policy)
	if err != nil {
		t.Fatal(err)
	}
	a := &API{Dependencies: Dependencies{Access: access, Documents: documents}}
	router := gin.New()
	group := router.Group("/api", func(c *gin.Context) {
		c.Set("actor", iam.Account{ID: 1})
		if _, err := a.authorizeDocuments(c); err != nil {
			a.fail(c, err)
		}
	})
	a.registerDocuments(group)
	return router, repository, policy
}

func TestDocumentWritesRejectDirectoriesAndPerFileArchival(t *testing.T) {
	for _, row := range []struct{ method, path, body string }{
		{"POST", "/api/projects/2/pages", `{"name":"folder","kind":"folder"}`},
		{"POST", "/api/projects/2/pages", `{"name":"page.jpg","kind":"image","parent_id":"21"}`},
		{"POST", "/api/projects/2/pages", `{"name":"page.jpg","kind":"image","parent_id":null}`},
		{"PATCH", "/api/pages/11", `{"parent_id":"21"}`},
		{"PATCH", "/api/pages/11", `{"parent_id":null}`},
		{"PATCH", "/api/pages/11", `{"move_to_root":true}`},
		{"PATCH", "/api/pages/11", `{"archived":true}`},
		{"PATCH", "/api/pages/11", `{"archived":false}`},
		{"PATCH", "/api/pages/11", `{"name":"changed.png"}`},
	} {
		t.Run(row.method+row.body, func(t *testing.T) {
			router, repository, policy := documentWriteRouter(t, true)
			request := httptest.NewRequest(row.method, row.path, strings.NewReader(row.body))
			request.Header.Set("Content-Type", "application/json")
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			if response.Code != 400 || repository.transactions != 0 || policy.resolves != 1 || policy.grants != 1 {
				t.Fatalf("unsupported write was not rejected at its boundary: %d, %s, %+v", response.Code, response.Body.String(), repository)
			}
		})
	}
}

func TestPageDisplayNameEditDoesNotChangePhysicalFilename(t *testing.T) {
	router, repository, _ := documentWriteRouter(t, true)
	request := httptest.NewRequest("PATCH", "/api/pages/11", strings.NewReader(`{"display_name":"第一页"}`))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != 200 || repository.page.Name != "page.jpg" || repository.page.DisplayName != "第一页" {
		t.Fatalf("rename changed filename or did not save display name: %d, %s, %+v", response.Code, response.Body.String(), repository.page)
	}
	var body documentPageResponse
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil || body.Name != "page.jpg" || body.DisplayName != "第一页" {
		t.Fatal("filename and display name DTO contract", response.Body.String(), err)
	}
}

func TestReplaceDocumentImageUsesPageAndKeepsCurrentSources(t *testing.T) {
	for _, row := range []struct {
		name, body string
		allowed    bool
		status     int
	}{
		{"replace", `{"asset_id":"7"}`, true, 200},
		{"missing asset", `{}`, true, 400},
		{"numeric asset", `{"asset_id":7}`, true, 400},
		{"zero asset", `{"asset_id":"0"}`, true, 400},
		{"unknown asset", `{"asset_id":"8"}`, true, 404},
		{"unsupported clear flag", `{"asset_id":"7","clear_sources":true}`, true, 400},
		{"forbidden", `{"asset_id":"7"}`, false, 403},
	} {
		t.Run(row.name, func(t *testing.T) {
			router, repository, policy := documentWriteRouter(t, row.allowed)
			request := httptest.NewRequest("PUT", "/api/pages/11/asset", strings.NewReader(row.body))
			request.Header.Set("Content-Type", "application/json")
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			if response.Code != row.status || policy.resolves != 1 || policy.grants != 1 || policy.resource.Kind != iam.ResourcePage {
				t.Fatal("replacement boundary or authorization", response.Code, response.Body.String(), policy)
			}
			if row.status != 200 {
				if *repository.page.AssetID != 9 {
					t.Fatal("rejected image replacement changed the page", repository)
				}
				return
			}
			var value documentPageResponse
			if err := json.Unmarshal(response.Body.Bytes(), &value); err != nil || value.ID != 11 || value.AssetID == nil || *value.AssetID != 7 || repository.page.Name != "replacement.png" || repository.sources[31].Raw != "保留的原文" || repository.sourceWrites != 0 {
				t.Fatal("replacement created another page or lost original edits", response.Body.String(), repository, err)
			}
		})
	}
}

func TestClearDocumentSourcesRequiresExplicitFreshSnapshotAndSourcePermission(t *testing.T) {
	for _, row := range []struct {
		name, body string
		allowed    bool
		permission string
		empty      bool
		status     int
	}{
		{"clear", `{"sources":[{"id":"31"}]}`, true, iam.EditSource, false, 200},
		{"empty", `{"sources":[]}`, true, iam.EditSource, true, 200},
		{"missing snapshot", `{}`, true, iam.EditSource, false, 400},
		{"null snapshot", `{"sources":null}`, true, iam.EditSource, false, 400},
		{"numeric id", `{"sources":[{"id":31}]}`, true, iam.EditSource, false, 400},
		{"duplicate id", `{"sources":[{"id":"31"},{"id":"31"}]}`, true, iam.EditSource, false, 400},
		{"stale snapshot", `{"sources":[{"id":"32"}]}`, true, iam.EditSource, false, 409},
		{"wrong permission", `{"sources":[{"id":"31"}]}`, true, iam.EditPage, false, 403},
		{"forbidden", `{"sources":[{"id":"31"}]}`, false, iam.EditSource, false, 403},
	} {
		t.Run(row.name, func(t *testing.T) {
			router, repository, policy := documentWriteRouter(t, row.allowed)
			policy.permission = row.permission
			if row.empty {
				repository.sources = nil
			}
			request := httptest.NewRequest("POST", "/api/pages/11/clear-sources", strings.NewReader(row.body))
			request.Header.Set("Content-Type", "application/json")
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			if response.Code != row.status || policy.resolves != 1 || policy.grants != 1 || policy.resource.Kind != iam.ResourcePage {
				t.Fatal("clear boundary or authorization", response.Code, response.Body.String(), policy)
			}
			if row.status != 200 {
				if repository.sourceWrites != 0 {
					t.Fatal("clear wrote before the full snapshot was validated", repository)
				}
				return
			}
			var value clearSourcesResponse
			if err := json.Unmarshal(response.Body.Bytes(), &value); err != nil || value.RemovedIDs == nil || *repository.page.AssetID != 9 {
				t.Fatal("clear result or unchanged image contract", response.Body.String(), err)
			}
			if row.empty {
				if len(value.RemovedIDs) != 0 || repository.sourceWrites != 0 {
					t.Fatal("empty clear did not remain empty", value)
				}
			} else if len(value.RemovedIDs) != 1 || value.RemovedIDs[0] != "31" || repository.sources[31].ID != 0 {
				t.Fatal("clear failed to remove the captured source", value, repository.sources)
			}
		})
	}
}

func TestDeleteDocumentUsesPagePermission(t *testing.T) {
	for _, row := range []struct {
		name    string
		allowed bool
		status  int
	}{
		{"delete", true, 204},
		{"forbidden", false, 403},
	} {
		t.Run(row.name, func(t *testing.T) {
			router, repository, policy := documentWriteRouter(t, row.allowed)
			response := httptest.NewRecorder()
			router.ServeHTTP(response, httptest.NewRequest("DELETE", "/api/pages/11", nil))
			if response.Code != row.status || policy.resolves != 1 || policy.grants != 1 || repository.deleted != (row.status == 204) {
				t.Fatalf("incorrect delete result: %d, %s, %+v", response.Code, response.Body.String(), repository)
			}
			if row.status != 204 {
				return
			}
			if response.Body.Len() != 0 {
				t.Fatal("204 deletion returned a response body")
			}
			response = httptest.NewRecorder()
			router.ServeHTTP(response, httptest.NewRequest("DELETE", "/api/pages/11", nil))
			if response.Code != 404 || repository.transactions != 1 {
				t.Fatalf("deleted document remained available: %d, %s", response.Code, response.Body.String())
			}
		})
	}
}

func (r *documentAccess) Resolve(_ context.Context, in iam.Resource) (iam.Scope, error) {
	r.resolves++
	r.resource = in
	return iam.Scope{Kind: "project", ID: 2534263333}, nil
}
func (r *documentAccess) Grants(context.Context, int64, iam.Scope) (iam.GrantSnapshot, error) {
	r.grants++
	return iam.GrantSnapshot{Direct: iam.Grant{Exists: true, Active: r.allowed, Permissions: []string{r.permission}}, Team: iam.Grant{Exists: true, Active: r.allowed}}, nil
}

type documentRead struct {
	editing.DocumentRepository
	comment editing.Comment
	reads   int
}

func (r *documentRead) Comment(context.Context, int64) (editing.Comment, error) {
	r.reads++
	return r.comment, nil
}

// Inventory checks the whole new document surface, with no legacy database dependency.
func TestCompleteDocumentEntryPolicies(t *testing.T) {
	gin.SetMode(gin.ReleaseMode)
	const id int64 = 877425098
	own := int64(860647479)
	rows := []struct {
		method     string
		path       string
		permission string
		kind       iam.ResourceKind
	}{
		{"GET", "/projects/:id/progress", iam.ReadProject, iam.ResourceProject},
		{"GET", "/projects/:id/pages", iam.ReadPage, iam.ResourceProject},
		{"POST", "/projects/:id/pages", iam.EditPage, iam.ResourceProject},
		{"GET", "/pages/:id", iam.ReadPage, iam.ResourcePage},
		{"PATCH", "/pages/:id", iam.EditPage, iam.ResourcePage},
		{"DELETE", "/pages/:id", iam.EditPage, iam.ResourcePage},
		{"PUT", "/pages/:id/asset", iam.EditPage, iam.ResourcePage},
		{"POST", "/pages/:id/sources", iam.EditSource, iam.ResourcePage},
		{"POST", "/pages/:id/clear-sources", iam.EditSource, iam.ResourcePage},
		{"GET", "/sources/:id/comments", iam.ReadPage, iam.ResourceSource},
		{"POST", "/sources/:id/comments", iam.EditCommentOwn, iam.ResourceSource},
		{"PATCH", "/comments/:id", iam.EditCommentOwn, iam.ResourceSource},
		{"DELETE", "/comments/:id", iam.EditCommentOwn, iam.ResourceSource},
	}
	for _, row := range rows {
		t.Run(row.method+row.path, func(t *testing.T) {
			accessRepo := &documentAccess{allowed: true, permission: row.permission}
			access, err := iam.NewAccessService(accessRepo)
			if err != nil {
				t.Fatal(err)
			}
			docsRepo := &documentRead{comment: editing.Comment{ID: id, SourceID: id, UserID: &own}}
			docs, err := editing.NewDocumentService(docsRepo)
			if err != nil {
				t.Fatal(err)
			}
			a := &API{Dependencies: Dependencies{Access: access, Documents: docs}}
			router := gin.New()
			router.Handle(row.method, "/api"+row.path, func(c *gin.Context) {
				c.Set("actor", iam.Account{ID: own})
				handled, err := a.authorizeDocuments(c)
				if !handled {
					t.Fatal("route has no document policy")
				}
				if err != nil {
					a.fail(c, err)
					return
				}
				c.Status(204)
			})
			url := "/api" + strings.ReplaceAll(row.path, ":id", strconv.FormatInt(id, 10))
			call := func() *httptest.ResponseRecorder {
				out := httptest.NewRecorder()
				router.ServeHTTP(out, httptest.NewRequest(row.method, url, nil))
				return out
			}
			out := call()
			if out.Code != 204 || accessRepo.resolves != 1 || accessRepo.grants != 1 || accessRepo.resource.Kind != row.kind {
				t.Fatal(out.Code, accessRepo, out.Body.String())
			}
			accessRepo.allowed = false
			out = call()
			if out.Code != 403 || accessRepo.resolves != 2 || accessRepo.grants != 2 {
				t.Fatal("denial or duplicate authorization", out.Code, accessRepo)
			}
			if strings.HasPrefix(row.path, "/comments/") {
				foreign := int64(300647895)
				docsRepo.comment.UserID = &foreign
				accessRepo.allowed = true
				out = call()
				if out.Code != 403 {
					t.Fatal("own capability edited foreign note")
				}
				accessRepo.permission = iam.EditCommentOthers
				out = call()
				if out.Code != 204 {
					t.Fatal("others capability denied")
				}
				if docsRepo.reads != 4 {
					t.Fatal("ownership not read exactly once per entry")
				}
			}
		})
	}
	body, err := json.Marshal(documentPageDTO(editing.Page{}))
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err = json.Unmarshal(body, &fields); err != nil || len(fields) != 7 {
		t.Fatal("public page contract", string(body), err)
	}
	for _, removed := range []string{"no_text", "created_at"} {
		if _, exists := fields[removed]; exists {
			t.Fatalf("removed page field exposed: %s", removed)
		}
	}
}

func TestDeleteSourceAuthorizesSourceEditOnceAndReturnsEmpty204(t *testing.T) {
	build := func(allowed bool) (*gin.Engine, *documentRepository, *documentAccess) {
		t.Helper()
		gin.SetMode(gin.ReleaseMode)
		repository := &documentRepository{
			page:    editing.Page{ID: 11, ProjectID: 2, Name: "page.jpg", DisplayName: "page", Kind: "image", AssetID: new(int64(9))},
			sources: map[int64]editing.Source{31: {ID: 31, ProjectID: 2, PageID: 11, Order: 1, Raw: "保留的原文", Requirement: "required"}},
		}
		documents, err := editing.NewDocumentService(repository)
		if err != nil {
			t.Fatal(err)
		}
		policy := &documentAccess{allowed: allowed, permission: iam.EditSource}
		access, err := iam.NewAccessService(policy)
		if err != nil {
			t.Fatal(err)
		}
		a := &API{Dependencies: Dependencies{Access: access, Documents: documents}}
		router := gin.New()
		group := router.Group("/api", func(c *gin.Context) {
			c.Set("actor", iam.Account{ID: 1})
			c.Next()
		}, a.authorize())
		a.registerEditing(group)
		return router, repository, policy
	}

	router, repository, policy := build(true)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest("DELETE", "/api/sources/31", nil))
	if response.Code != 204 || response.Body.Len() != 0 {
		t.Fatalf("delete source response: %d %q", response.Code, response.Body.String())
	}
	if _, exists := repository.sources[31]; exists || repository.transactions != 1 || repository.sourceWrites != 1 {
		t.Fatalf("delete did not run once in its transaction: %+v", repository)
	}
	if policy.resolves != 1 || policy.grants != 1 || policy.permission != iam.EditSource || policy.resource.Kind != iam.ResourceSource {
		t.Fatalf("delete authorized the wrong boundary: %+v", policy)
	}

	deniedRouter, deniedRepository, deniedPolicy := build(false)
	denied := httptest.NewRecorder()
	deniedRouter.ServeHTTP(denied, httptest.NewRequest("DELETE", "/api/sources/31", nil))
	if denied.Code != 403 || deniedRepository.transactions != 0 || deniedRepository.sourceWrites != 0 {
		t.Fatalf("unauthorized delete reached the writer: %d %+v", denied.Code, deniedRepository)
	}
	if _, exists := deniedRepository.sources[31]; !exists {
		t.Fatal("unauthorized delete removed the source")
	}
	if deniedPolicy.permission != iam.EditSource || deniedPolicy.resource.Kind != iam.ResourceSource {
		t.Fatalf("denied delete checked the wrong boundary: %+v", deniedPolicy)
	}
}

func TestSourceCreateOrderIsOptionalPositiveAndUsesSourceContract(t *testing.T) {
	for _, row := range []struct {
		name, body string
		status     int
		order      int64
	}{
		{"append", `{"raw":"新增"}`, 201, 2},
		{"insert", `{"raw":"新增","order":1}`, 201, 1},
		{"zero", `{"raw":"新增","order":0}`, 400, 0},
		{"negative", `{"raw":"新增","order":-1}`, 400, 0},
		{"retired field", `{"raw":"新增","order_key":1}`, 400, 0},
	} {
		t.Run(row.name, func(t *testing.T) {
			router, repository, policy := documentWriteRouter(t, true)
			policy.permission = iam.EditSource
			request := httptest.NewRequest("POST", "/api/pages/11/sources", strings.NewReader(row.body))
			request.Header.Set("Content-Type", "application/json")
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			if response.Code != row.status {
				t.Fatalf("order boundary: %d %s", response.Code, response.Body.String())
			}
			if row.status != 201 {
				if repository.transactions != 0 || repository.sourceWrites != 0 {
					t.Fatal("invalid source order reached the writer")
				}
				return
			}
			var fields map[string]any
			if err := json.Unmarshal(response.Body.Bytes(), &fields); err != nil {
				t.Fatal(err)
			}
			if fields["order"] != float64(row.order) || fields["order_key"] != nil {
				t.Fatal("source response did not publish only its current order", fields)
			}
			if repository.sources[32].Order != row.order || len(repository.sources) != 2 {
				t.Fatal("source create lost its requested order", repository.sources)
			}
		})
	}
}
