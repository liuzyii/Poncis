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

type documentDeleteRepository struct {
	editing.DocumentRepository
	file         editing.File
	page         editing.FileVersion
	asset        editing.AssetReference
	sources      map[int64]editing.Source
	transactions int
	sourceWrites int
	deleted      bool
}

type documentDeleteWriter struct {
	editing.DocumentWriter
	repository *documentDeleteRepository
	deleted    bool
	stored     *editing.File
	page       editing.FileVersion
	sources    map[int64]editing.Source
}

func (r *documentDeleteRepository) File(context.Context, int64) (editing.File, error) {
	if r.deleted {
		return editing.File{}, &biz.Error{Code: biz.CodeNotFound, Message: "File does not exist"}
	}
	return r.file, nil
}

func (r *documentDeleteRepository) WithinDocument(ctx context.Context, _ int64, run func(editing.DocumentWriter) error) error {
	r.transactions++
	w := &documentDeleteWriter{repository: r, page: r.page, sources: map[int64]editing.Source{}}
	for id, source := range r.sources {
		w.sources[id] = source
	}
	if err := run(w); err != nil {
		return err
	}
	r.deleted = w.deleted
	r.page, r.sources = w.page, w.sources
	if w.stored != nil {
		r.file = *w.stored
	}
	return nil
}

func (w *documentDeleteWriter) LockChapter(context.Context, int64) (bool, error) { return false, nil }
func (w *documentDeleteWriter) LockFile(context.Context, int64) (editing.FileState, error) {
	return editing.FileState{File: w.repository.file}, nil
}
func (w *documentDeleteWriter) HasChildren(context.Context, int64) (bool, error) { return false, nil }
func (w *documentDeleteWriter) DeleteFile(context.Context, editing.File) error {
	w.deleted = true
	return nil
}
func (w *documentDeleteWriter) Notify(context.Context, int64, int64, string) error { return nil }
func (w *documentDeleteWriter) StoreFile(_ context.Context, in editing.File) (editing.File, error) {
	in.Version++
	w.stored = &in
	return in, nil
}
func (w *documentDeleteWriter) LockPage(context.Context, int64) (editing.PageState, error) {
	file := w.repository.file
	if w.stored != nil {
		file = *w.stored
	}
	return editing.PageState{FileState: editing.FileState{File: file}, Version: w.page}, nil
}
func (w *documentDeleteWriter) Asset(_ context.Context, projectID, assetID int64) (editing.AssetReference, error) {
	asset := w.repository.asset
	if asset.ProjectID != projectID || asset.ID != assetID {
		return editing.AssetReference{}, &biz.Error{Code: biz.CodeNotFound, Message: "Asset not found"}
	}
	return asset, nil
}
func (w *documentDeleteWriter) ReplacePageImage(_ context.Context, page editing.PageState, asset editing.AssetReference) (editing.FileVersion, error) {
	file := page.File
	file.Name, file.Version = asset.Name, file.Version+1
	w.stored = &file
	w.page.AssetID = new(asset.ID)
	w.page.SourceSetVersion++
	return w.page, nil
}
func (w *documentDeleteWriter) PageSources(context.Context, int64) ([]editing.Source, error) {
	values := []editing.Source{}
	for _, source := range w.sources {
		if !source.Archived {
			values = append(values, source)
		}
	}
	return values, nil
}
func (w *documentDeleteWriter) LoadSource(_ context.Context, id int64) (editing.SourcePage, error) {
	return editing.SourcePage{Source: w.sources[id], Kind: "image", CurrentVersion: true}, nil
}
func (w *documentDeleteWriter) StoreSource(_ context.Context, change editing.SourceChange) (editing.Source, error) {
	w.repository.sourceWrites++
	value := change.Value
	value.Version++
	w.sources[value.ID] = value
	w.page.SourceSetVersion++
	return value, nil
}
func (w *documentDeleteWriter) BumpSourceSetVersion(context.Context, editing.FileVersion) (editing.FileVersion, error) {
	w.page.SourceSetVersion++
	return w.page, nil
}

func documentWriteRouter(t *testing.T, allowed bool) (*gin.Engine, *documentDeleteRepository, *documentAccess) {
	t.Helper()
	gin.SetMode(gin.ReleaseMode)
	repository := &documentDeleteRepository{
		file:    editing.File{ID: 11, ProjectID: 2, Name: "page.jpg", DisplayName: "page", Kind: "image", Version: 3, ActiveVersionID: new(int64(22))},
		page:    editing.FileVersion{ID: 22, FileID: 11, ProjectID: 2, VersionNo: 1, AssetID: new(int64(9)), SourceSetVersion: 5},
		asset:   editing.AssetReference{ID: 7, ProjectID: 2, Name: "replacement.png", Status: "ready", AccessState: "open", Purpose: "source_image"},
		sources: map[int64]editing.Source{31: {ID: 31, ProjectID: 2, FileVersionID: 22, Content: "保留的原文", Version: 2, TextVersion: 1, Requirement: "required"}},
	}
	documents, err := editing.NewDocumentService(repository)
	if err != nil {
		t.Fatal(err)
	}
	policy := &documentAccess{allowed: allowed, permission: iam.EditFile}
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
		{"POST", "/api/projects/2/files", `{"name":"folder","kind":"folder"}`},
		{"POST", "/api/projects/2/files", `{"name":"page.jpg","kind":"image","parent_id":"21"}`},
		{"POST", "/api/projects/2/files", `{"name":"page.jpg","kind":"image","parent_id":null}`},
		{"PATCH", "/api/files/11", `{"expected_version":3,"parent_id":"21"}`},
		{"PATCH", "/api/files/11", `{"expected_version":3,"parent_id":null}`},
		{"PATCH", "/api/files/11", `{"expected_version":3,"move_to_root":true}`},
		{"PATCH", "/api/files/11", `{"expected_version":3,"archived":true}`},
		{"PATCH", "/api/files/11", `{"expected_version":3,"archived":false}`},
		{"PATCH", "/api/files/11", `{"expected_version":3,"name":"changed.png"}`},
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

func TestFileDisplayNameEditDoesNotChangePhysicalFilename(t *testing.T) {
	router, repository, _ := documentWriteRouter(t, true)
	request := httptest.NewRequest("PATCH", "/api/files/11", strings.NewReader(`{"expected_version":3,"display_name":"第一页"}`))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != 200 || repository.file.Name != "page.jpg" || repository.file.DisplayName != "第一页" || repository.file.Version != 4 {
		t.Fatalf("rename changed filename or did not save display name: %d, %s, %+v", response.Code, response.Body.String(), repository.file)
	}
	var body fileResponse
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil || body.Name != "page.jpg" || body.DisplayName != "第一页" {
		t.Fatal("filename and display name DTO contract", response.Body.String(), err)
	}
}

func TestReplaceDocumentImageUsesFileRevisionAndKeepsCurrentPage(t *testing.T) {
	for _, row := range []struct {
		name, body string
		allowed    bool
		status     int
	}{
		{"replace", `{"asset_id":"7","expected_version":3}`, true, 200},
		{"missing asset", `{"expected_version":3}`, true, 400},
		{"numeric asset", `{"asset_id":7,"expected_version":3}`, true, 400},
		{"missing revision", `{"asset_id":"7"}`, true, 400},
		{"zero revision", `{"asset_id":"7","expected_version":0}`, true, 400},
		{"stale revision", `{"asset_id":"7","expected_version":2}`, true, 409},
		{"unknown asset", `{"asset_id":"8","expected_version":3}`, true, 404},
		{"unsupported clear flag", `{"asset_id":"7","expected_version":3,"clear_sources":true}`, true, 400},
		{"forbidden", `{"asset_id":"7","expected_version":3}`, false, 403},
	} {
		t.Run(row.name, func(t *testing.T) {
			router, repository, policy := documentWriteRouter(t, row.allowed)
			request := httptest.NewRequest("PUT", "/api/files/11/image", strings.NewReader(row.body))
			request.Header.Set("Content-Type", "application/json")
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			if response.Code != row.status || policy.resolves != 1 || policy.grants != 1 || policy.resource.Kind != iam.ResourceFile {
				t.Fatal("replacement boundary or authorization", response.Code, response.Body.String(), policy)
			}
			if row.status != 200 {
				if repository.file.Version != 3 || *repository.page.AssetID != 9 || repository.page.SourceSetVersion != 5 || repository.sources[31].Archived {
					t.Fatal("rejected image replacement changed the page", repository)
				}
				return
			}
			var value versionResponse
			if err := json.Unmarshal(response.Body.Bytes(), &value); err != nil || value.ID != 22 || value.AssetID == nil || *value.AssetID != 7 || value.SourceSetVersion != 6 || repository.file.Name != "replacement.png" || repository.file.DisplayName != "page" || repository.file.Version != 4 || *repository.file.ActiveVersionID != 22 || repository.sources[31].Content != "保留的原文" || repository.sourceWrites != 0 {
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
		{"clear", `{"expected_version":5,"sources":[{"id":"31","expected_version":2}]}`, true, iam.EditSource, false, 200},
		{"empty", `{"expected_version":5,"sources":[]}`, true, iam.EditSource, true, 200},
		{"missing snapshot", `{"expected_version":5}`, true, iam.EditSource, false, 400},
		{"null snapshot", `{"expected_version":5,"sources":null}`, true, iam.EditSource, false, 400},
		{"missing page revision", `{"sources":[]}`, true, iam.EditSource, false, 400},
		{"numeric id", `{"expected_version":5,"sources":[{"id":31,"expected_version":2}]}`, true, iam.EditSource, false, 400},
		{"missing row revision", `{"expected_version":5,"sources":[{"id":"31"}]}`, true, iam.EditSource, false, 400},
		{"duplicate id", `{"expected_version":5,"sources":[{"id":"31","expected_version":2},{"id":"31","expected_version":2}]}`, true, iam.EditSource, false, 400},
		{"stale page", `{"expected_version":4,"sources":[{"id":"31","expected_version":2}]}`, true, iam.EditSource, false, 409},
		{"stale row", `{"expected_version":5,"sources":[{"id":"31","expected_version":1}]}`, true, iam.EditSource, false, 409},
		{"incomplete page", `{"expected_version":5,"sources":[]}`, true, iam.EditSource, false, 409},
		{"wrong permission", `{"expected_version":5,"sources":[{"id":"31","expected_version":2}]}`, true, iam.EditFile, false, 403},
		{"forbidden", `{"expected_version":5,"sources":[{"id":"31","expected_version":2}]}`, false, iam.EditSource, false, 403},
	} {
		t.Run(row.name, func(t *testing.T) {
			router, repository, policy := documentWriteRouter(t, row.allowed)
			policy.permission = row.permission
			if row.empty {
				repository.sources = nil
			}
			request := httptest.NewRequest("POST", "/api/file-versions/22/clear-sources", strings.NewReader(row.body))
			request.Header.Set("Content-Type", "application/json")
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			if response.Code != row.status || policy.resolves != 1 || policy.grants != 1 || policy.resource.Kind != iam.ResourceFileVersion {
				t.Fatal("clear boundary or authorization", response.Code, response.Body.String(), policy)
			}
			if row.status != 200 {
				if repository.sourceWrites != 0 || repository.page.SourceSetVersion != 5 {
					t.Fatal("clear wrote before the full snapshot was validated", repository)
				}
				return
			}
			var value clearSourcesResponse
			if err := json.Unmarshal(response.Body.Bytes(), &value); err != nil || value.RemovedIDs == nil || value.SourceSetVersion != 6 || repository.file.Version != 3 || *repository.page.AssetID != 9 {
				t.Fatal("clear result or unchanged image contract", response.Body.String(), err)
			}
			if row.empty {
				if len(value.RemovedIDs) != 0 || repository.sourceWrites != 0 {
					t.Fatal("empty clear did not remain empty", value)
				}
			} else if len(value.RemovedIDs) != 1 || value.RemovedIDs[0] != "31" || !repository.sources[31].Archived || repository.sources[31].Content != "保留的原文" {
				t.Fatal("clear failed to archive while preserving original record", value, repository.sources)
			}
		})
	}
}

func TestDeleteDocumentUsesRevisionAndFilePermission(t *testing.T) {
	for _, row := range []struct {
		name, query string
		allowed     bool
		status      int
	}{
		{"delete", "3", true, 204},
		{"missing revision", "", true, 400},
		{"zero revision", "0", true, 400},
		{"invalid revision", "bad", true, 400},
		{"overflow revision", "9223372036854775808", true, 400},
		{"stale revision", "2", true, 409},
		{"forbidden", "3", false, 403},
	} {
		t.Run(row.name, func(t *testing.T) {
			router, repository, policy := documentWriteRouter(t, row.allowed)
			response := httptest.NewRecorder()
			router.ServeHTTP(response, httptest.NewRequest("DELETE", "/api/files/11?expected_version="+row.query, nil))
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
			router.ServeHTTP(response, httptest.NewRequest("DELETE", "/api/files/11?expected_version=3", nil))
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
		{"GET", "/projects/:id/files", iam.ReadFile, iam.ResourceProject},
		{"POST", "/projects/:id/files", iam.EditFile, iam.ResourceProject},
		{"GET", "/files/:id", iam.ReadFile, iam.ResourceFile},
		{"PATCH", "/files/:id", iam.EditFile, iam.ResourceFile},
		{"DELETE", "/files/:id", iam.EditFile, iam.ResourceFile},
		{"POST", "/files/:id/versions", iam.EditFile, iam.ResourceFile},
		{"PUT", "/files/:id/image", iam.EditFile, iam.ResourceFile},
		{"PUT", "/files/:id/active-version", iam.EditFile, iam.ResourceFile},
		{"GET", "/file-versions/:id", iam.ReadFile, iam.ResourceFileVersion},
		{"PUT", "/file-versions/:id/no-text", iam.EditSource, iam.ResourceFileVersion},
		{"POST", "/file-versions/:id/sources", iam.EditSource, iam.ResourceFileVersion},
		{"POST", "/file-versions/:id/clear-sources", iam.EditSource, iam.ResourceFileVersion},
		{"GET", "/sources/:id/comments", iam.ReadFile, iam.ResourceSource},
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
	body, err := json.Marshal(versionDTO(editing.FileVersion{}))
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err = json.Unmarshal(body, &fields); err != nil || fields["created_at"] != nil || len(fields) != 8 {
		t.Fatal("nullable public version contract", string(body), err)
	}
}
