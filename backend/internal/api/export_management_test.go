package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/delivery"
	"poncis/backend/internal/biz/iam"
	"poncis/backend/internal/biz/tasks"
)

const (
	exportAPIProjectID int64 = 31
	exportAPIActorID   int64 = 51
	exportAPITaskID    int64 = 9007199254741001
	exportAPIAssetID   int64 = 9007199254741002
)

func unusedExportBuffer() (delivery.ArtifactBuffer, error) {
	return nil, errors.New("HTTP entry tests do not execute export workers")
}

type exportAPIRepository struct {
	tasks.Repository
	delivery.ExportRepository
	delivery.AssetRepository
	record        delivery.ExportRecord
	asset         delivery.Asset
	query         delivery.ExportListQuery
	page          biz.PageResult[delivery.ExportListItem]
	listCalls     int
	transactions  int
	actorID       int64
	input         delivery.ExportInput
	projectID     int64
	queued        int
	removed       int
	retries       int
	retrySnapshot delivery.Snapshot
	locked        []string
}

func (r *exportAPIRepository) Export(context.Context, int64) (delivery.ExportRecord, error) {
	return r.record, nil
}
func (r *exportAPIRepository) Asset(context.Context, int64) (delivery.Asset, error) {
	return r.asset, nil
}
func (r *exportAPIRepository) ListExports(_ context.Context, query delivery.ExportListQuery) (biz.PageResult[delivery.ExportListItem], error) {
	r.listCalls++
	r.query = query
	return r.page, nil
}
func (r *exportAPIRepository) WithinExport(ctx context.Context, actorID int64, run func(delivery.ExportWriter) error) error {
	r.transactions++
	r.actorID = actorID
	return run(&exportAPIWriter{repo: r})
}

func (r *exportAPIRepository) GroupIDForTask(context.Context, string, int64) (int64, error) {
	return 1, nil
}
func (r *exportAPIRepository) Scope(context.Context, int64) (tasks.GroupScope, error) {
	return tasks.GroupScope{TeamID: 7, ProjectIDs: []int64{r.record.Task.ProjectID}}, nil
}
func (r *exportAPIRepository) Detail(_ context.Context, access tasks.Access, _ int64, _ tasks.Filter) (tasks.Detail, error) {
	value := r.record.Task
	if access.Actor.ID != value.InitiatedBy && !access.Actor.Admin {
		return tasks.Detail{}, &biz.Error{Code: biz.CodeForbidden}
	}
	return tasks.Detail{Group: tasks.Group{ID: 1, Kind: "export", Status: value.Status, InitiatedBy: value.InitiatedBy, CanDelete: value.Status != "running"}}, nil
}
func (r *exportAPIRepository) DeleteGroup(_ context.Context, access tasks.Access, _ int64) error {
	r.removed++
	r.actorID = access.Actor.ID
	r.asset.Status = "archived"
	return nil
}

type exportAPIWriter struct {
	delivery.ExportWriter
	repo *exportAPIRepository
}

func (w *exportAPIWriter) RecordWorkRun(context.Context, tasks.Record) (int64, error) {
	return 1, nil
}

func (w *exportAPIWriter) Freeze(_ context.Context, projectID int64, _ delivery.ExportInput) (delivery.Snapshot, error) {
	w.repo.projectID = projectID
	return delivery.Snapshot{
		Project: delivery.SnapshotProject{ID: projectID, Name: "current chapter"},
		Pages:   []delivery.ExportPage{{Path: "current.png"}},
	}, nil
}
func (w *exportAPIWriter) CreateExport(_ context.Context, projectID, actorID int64, input delivery.ExportInput, snapshot delivery.Snapshot) (delivery.ExportTask, error) {
	w.repo.input = input
	w.repo.record = delivery.ExportRecord{Task: delivery.ExportTask{Base: tasks.Base{ID: exportAPITaskID, ProjectID: projectID, InitiatedBy: actorID, Status: "queued"},
		ScopePageID: input.ScopePageID,
		Mode:        input.Mode,
		Format:      input.Format}, Snapshot: snapshot}
	return w.repo.record.Task, nil
}
func (w *exportAPIWriter) EnqueueExport(context.Context, int64) error {
	w.repo.queued++
	return nil
}
func (w *exportAPIWriter) LockProject(context.Context, int64) error {
	w.repo.locked = append(w.repo.locked, "project")
	return nil
}
func (w *exportAPIWriter) LockExport(context.Context, int64) (delivery.ExportRecord, error) {
	w.repo.locked = append(w.repo.locked, "export")
	return w.repo.record, nil
}
func (w *exportAPIWriter) RemoveExportArtifact(context.Context, delivery.ExportTask) error {
	w.repo.removed++
	w.repo.asset.Status = "archived"
	return nil
}

type exportAPIAccess struct {
	permission string
	resource   iam.Resource
	resolves   int
	grants     int
}

func (r *exportAPIAccess) Resolve(_ context.Context, resource iam.Resource) (iam.Scope, error) {
	r.resolves++
	r.resource = resource
	return iam.Scope{Kind: "project", ID: resource.ID}, nil
}
func (r *exportAPIAccess) Grants(context.Context, int64, iam.Scope) (iam.GrantSnapshot, error) {
	r.grants++
	return iam.GrantSnapshot{Direct: iam.Grant{Exists: true, Active: true, Permissions: []string{r.permission}}, Team: iam.Grant{Exists: true, Active: true}}, nil
}

type exportAPIStore struct {
	delivery.ObjectStore
	signed   int
	location delivery.ObjectRef
	options  delivery.ReadOptions
}

func (s *exportAPIStore) SignRead(_ context.Context, location delivery.ObjectRef, options delivery.ReadOptions) (delivery.SignedURL, error) {
	s.signed++
	s.location, s.options = location, options
	return delivery.SignedURL{URL: "https://download.example.test/shared-file?signature=opaque", ExpiresAt: time.Date(2026, 10, 11, 12, 0, 0, 0, time.UTC)}, nil
}

func newExportAPI(t *testing.T, actor iam.Account, permission string) (*gin.Engine, *exportAPIRepository, *exportAPIAccess, *exportAPIStore) {
	t.Helper()
	gin.SetMode(gin.ReleaseMode)
	repo := &exportAPIRepository{
		record: delivery.ExportRecord{Task: delivery.ExportTask{Base: tasks.Base{ID: exportAPITaskID, ProjectID: exportAPIProjectID, InitiatedBy: exportAPIActorID, Status: "succeeded"},
			ArtifactAssetID: new(exportAPIAssetID)}, Snapshot: delivery.Snapshot{Pages: []delivery.ExportPage{}, Warnings: []delivery.Warning{}}},
		asset: delivery.Asset{ID: exportAPIAssetID, ProjectID: exportAPIProjectID, Purpose: "export", Name: "作品.zip", Status: "ready", AccessState: "open", Location: delivery.ObjectRef{Path: "private-artifact-path"}},
	}
	store := &exportAPIStore{}
	assets, err := delivery.NewAssetService(repo, store, delivery.AssetOptions{URLTTL: 15 * time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	exports, err := delivery.NewExportService(repo, store, unusedExportBuffer, delivery.AssetOptions{OutputPrefix: "private-outputs/"})
	if err != nil {
		t.Fatal(err)
	}
	grants := &exportAPIAccess{permission: permission}
	access, err := iam.NewAccessService(grants)
	if err != nil {
		t.Fatal(err)
	}
	a := &API{Dependencies: Dependencies{DeliveryAssets: assets, DeliveryExports: exports, Tasks: mustExportTaskService(t, repo), Access: access}}
	router := gin.New()
	router.Use(a.security())
	group := router.Group("/api", func(c *gin.Context) { c.Set("actor", actor) }, a.authorize())
	a.registerDeliveryDomain(group)
	return router, repo, grants, store
}

func exportAPICall(router *gin.Engine, method, path, body, key string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	if key != "" {
		request.Header.Set("Idempotency-Key", key)
	}
	out := httptest.NewRecorder()
	router.ServeHTTP(out, request)
	return out
}

func TestExportListPublishesSharedRowsAndPagination(t *testing.T) {
	for _, admin := range []bool{false, true} {
		t.Run(strconv.FormatBool(admin), func(t *testing.T) {
			actor := iam.Account{ID: exportAPIActorID, Admin: admin}
			router, repo, access, _ := newExportAPI(t, actor, iam.ReadPage)
			repo.page = biz.PageResult[delivery.ExportListItem]{Items: []delivery.ExportListItem{
				{Task: repo.record.Task, ProjectName: "作品", ProjectSetName: "项目集", CreatedByName: "其他成员", ArtifactName: new("作品.zip"), SizeBytes: new(int64(2048)), Available: true},
			}, NextCursor: exportAPITaskID}
			repo.page.Items[0].Task.InitiatedBy = 52
			out := exportAPICall(router, "GET", "/api/projects/31/exports?after=9007199254741003&limit=1", "", "")
			if out.Code != 200 || out.Header().Get("X-Next-Cursor") != strconv.FormatInt(exportAPITaskID, 10) {
				t.Fatal(out.Code, out.Header(), out.Body.String())
			}
			want := delivery.ExportListQuery{ProjectID: exportAPIProjectID, Page: biz.Page{After: 9007199254741003, Limit: 1}}
			if repo.query != want || repo.listCalls != 1 {
				t.Fatal("project/pagination contract", repo.query)
			}
			if access.resolves != 1 || access.resource != (iam.Resource{Kind: iam.ResourceProject, ID: exportAPIProjectID}) || (!admin && access.grants != 1) || (admin && access.grants != 0) {
				t.Fatal("list authorization repeated or wrong scope", access)
			}
			var rows []map[string]any
			if err := json.Unmarshal(out.Body.Bytes(), &rows); err != nil {
				t.Fatal(err)
			}
			if len(rows) != 1 || len(rows[0]) != 18 || rows[0]["id"] != strconv.FormatInt(exportAPITaskID, 10) || rows[0]["created_by"] != "52" || rows[0]["size_bytes"] != float64(2048) || rows[0]["available"] != true {
				t.Fatal("shared list DTO", rows)
			}
			if strings.Contains(out.Body.String(), "private-") || strings.Contains(out.Body.String(), "request_key") {
				t.Fatal("private export data leaked", out.Body.String())
			}
		})
	}
	router, repo, _, _ := newExportAPI(t, iam.Account{ID: exportAPIActorID}, iam.ReadPage)
	out := exportAPICall(router, "GET", "/api/projects/31/exports", "", "")
	if out.Code != 200 || strings.TrimSpace(out.Body.String()) != "[]" || out.Header().Get("X-Next-Cursor") != "" || repo.query.Page.Limit != 200 {
		t.Fatal("empty/final page contract", out.Code, out.Body.String(), repo.query)
	}
}

func TestExportListRejectsInvalidOrAmbiguousParameters(t *testing.T) {
	for _, query := range []string{"after=0", "after=invalid", "after=9223372036854775808", "after=1&after=2", "limit=0", "limit=501", "limit=x", "limit=1&limit=2"} {
		t.Run(query, func(t *testing.T) {
			router, repo, _, _ := newExportAPI(t, iam.Account{ID: exportAPIActorID}, iam.ReadPage)
			out := exportAPICall(router, "GET", "/api/projects/31/exports?"+query, "", "")
			if out.Code != 400 || repo.listCalls != 0 {
				t.Fatal("invalid list parameter reached repository", out.Code, repo.listCalls, out.Body.String())
			}
		})
	}
	router, repo, access, _ := newExportAPI(t, iam.Account{ID: exportAPIActorID}, iam.Export)
	out := exportAPICall(router, "GET", "/api/projects/31/exports", "", "")
	if out.Code != 403 || repo.listCalls != 0 || access.grants != 1 {
		t.Fatal("listing lacks file.read", out.Code, out.Body.String())
	}
	for _, id := range []string{"0", "-1", "01", "wrong", "9223372036854775808"} {
		t.Run("project "+id, func(t *testing.T) {
			router, repo, access, _ := newExportAPI(t, iam.Account{ID: exportAPIActorID}, iam.ReadPage)
			out := exportAPICall(router, "GET", "/api/projects/"+id+"/exports", "", "")
			if out.Code != 400 || repo.listCalls != 0 || access.resolves != 0 {
				t.Fatal("invalid path project reached authorization/repository", out.Code, repo.listCalls, access.resolves)
			}
		})
	}
}

func TestExportListHasOnlyAProjectEntry(t *testing.T) {
	router, repo, access, _ := newExportAPI(t, iam.Account{ID: exportAPIActorID}, iam.ReadPage)
	out := exportAPICall(router, "GET", "/api/teams/91/exports", "", "")
	if out.Code != 404 || repo.listCalls != 0 || access.resolves != 0 {
		t.Fatal("obsolete team export entry remains", out.Code, repo.listCalls, access.resolves)
	}
	out = exportAPICall(router, "GET", "/api/projects/31/exports?project_id=32", "", "")
	if out.Code != 200 || repo.query.ProjectID != exportAPIProjectID || access.resource != (iam.Resource{Kind: iam.ResourceProject, ID: exportAPIProjectID}) {
		t.Fatal("query redirected the project export scope", out.Code, repo.query, access.resource)
	}
}

func TestExportCreationUsesServerScopeAndRejectsOldInput(t *testing.T) {
	for _, tc := range []struct {
		name, body, key, mode, format string
		scope                         *int64
		status                        int
	}{
		{name: "defaults", body: `{}`, key: "request", mode: "draft", format: "labelplus", status: 202},
		{name: "zip scope", body: `{"format":"zip","mode":"proofread_only","scope_page_id":"71"}`, key: "request", mode: "proofread_only", format: "zip", scope: new(int64(71)), status: 202},
		{name: "labelplus", body: `{"format":"labelplus","mode":"draft"}`, key: "request", mode: "draft", format: "labelplus", status: 202},
		{name: "unknown field", body: `{"created_by":"52"}`, key: "request", status: 400},
		{name: "invalid format", body: `{"format":"pdf"}`, key: "request", status: 400},
		{name: "invalid mode", body: `{"mode":"all"}`, key: "request", status: 400},
		{name: "zero scope", body: `{"scope_page_id":"0"}`, key: "request", status: 400},
		{name: "numeric scope", body: `{"scope_page_id":71}`, key: "request", status: 400},
		{name: "null object", body: `null`, key: "request", status: 400},
		{name: "without client key", body: `{}`, mode: "draft", format: "labelplus", status: 202},
	} {
		t.Run(tc.name, func(t *testing.T) {
			router, repo, access, _ := newExportAPI(t, iam.Account{ID: exportAPIActorID}, iam.Export)
			out := exportAPICall(router, "POST", "/api/projects/31/exports", tc.body, tc.key)
			if out.Code != tc.status || access.grants != 1 {
				t.Fatal(out.Code, access, out.Body.String())
			}
			if tc.status != 202 {
				if repo.queued != 0 {
					t.Fatal("invalid export queued")
				}
				return
			}
			if repo.projectID != exportAPIProjectID || repo.actorID != exportAPIActorID || repo.input.Mode != tc.mode || repo.input.Format != tc.format || repo.queued != 1 {
				t.Fatal("server-resolved export admission", repo)
			}
			if (repo.input.ScopePageID == nil) != (tc.scope == nil) || (tc.scope != nil && *repo.input.ScopePageID != *tc.scope) {
				t.Fatal("scope file changed", repo.input)
			}
			if out.Body.String() != `{"task_id":"9007199254741001"}` {
				t.Fatal("task ID lost precision", out.Body.String())
			}
		})
	}
	router, repo, _, _ := newExportAPI(t, iam.Account{ID: exportAPIActorID}, iam.ReadPage)
	out := exportAPICall(router, "POST", "/api/projects/31/exports", `{}`, "request")
	if out.Code != 403 || repo.transactions != 0 {
		t.Fatal("reader created export", out.Code)
	}
}

func TestExportDeletionUsesCommonTaskRemoval(t *testing.T) {
	for _, tc := range []struct {
		name, status, permission string
		owner                    int64
		admin                    bool
		code                     int
	}{
		{name: "creator", status: "succeeded", owner: exportAPIActorID, permission: iam.Export, code: 204},
		{name: "site administrator", status: "succeeded", owner: 52, admin: true, permission: iam.ReadPage, code: 204},
		{name: "other team exporter", status: "succeeded", owner: 52, permission: iam.Export, code: 403},
		{name: "creator reader only", status: "succeeded", owner: exportAPIActorID, permission: iam.ReadPage, code: 403},
		{name: "queued", status: "queued", owner: exportAPIActorID, permission: iam.Export, code: 204},
		{name: "running", status: "running", owner: exportAPIActorID, permission: iam.Export, code: 409},
		{name: "failed", status: "failed", owner: exportAPIActorID, permission: iam.Export, code: 204},
		{name: "cancelled", status: "cancelled", owner: exportAPIActorID, permission: iam.Export, code: 204},
	} {
		t.Run(tc.name, func(t *testing.T) {
			router, repo, access, _ := newExportAPI(t, iam.Account{ID: exportAPIActorID, Admin: tc.admin}, tc.permission)
			repo.record.Task.Status, repo.record.Task.InitiatedBy = tc.status, tc.owner
			out := exportAPICall(router, "DELETE", "/api/exports/9007199254741001", "", "")
			if out.Code != tc.code || (!tc.admin && access.grants != 1) || (tc.admin && access.grants != 0) {
				t.Fatal(out.Code, access, out.Body.String())
			}
			if access.resource != (iam.Resource{Kind: iam.ResourceProject, ID: exportAPIProjectID}) {
				t.Fatal("removal used export ID as owner", access.resource)
			}
			if tc.code != 204 {
				if repo.removed != 0 {
					t.Fatal("refused removal retired artifact")
				}
				return
			}
			if out.Body.Len() != 0 || repo.removed != 1 || repo.actorID != exportAPIActorID {
				t.Fatal("removal response/transaction", out.Body.String(), repo.locked)
			}
			if repo.asset.Status != "archived" {
				t.Fatal("removal lost history or retained artifact", repo.record.Task, repo.asset)
			}
		})
	}
}

func TestExportReaderDownloadsAnotherMembersArtifact(t *testing.T) {
	router, repo, access, store := newExportAPI(t, iam.Account{ID: exportAPIActorID}, iam.ReadPage)
	out := exportAPICall(router, "GET", "/api/assets/9007199254741002/access?variant=download", "", "")
	if out.Code != 200 || access.grants != 1 || store.signed != 1 || store.options.DownloadName != "作品.zip" || store.options.TTL != 15*time.Minute || store.location != repo.asset.Location {
		t.Fatal("shared artifact download", out.Code, store, out.Body.String())
	}
	var response map[string]any
	if err := json.Unmarshal(out.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if len(response) != 2 || response["url"] != "https://download.example.test/shared-file?signature=opaque" || response["expires_at"] != "2026-10-11T12:00:00Z" || strings.Contains(out.Body.String(), "private-") {
		t.Fatal("signed URL protocol", response)
	}
	repo.asset.Status = "archived"
	out = exportAPICall(router, "GET", "/api/assets/9007199254741002/access?variant=download", "", "")
	if out.Code != 503 || store.signed != 1 {
		t.Fatal("retired artifact still signed", out.Code)
	}
}

func (w *exportAPIWriter) RetryExport(_ context.Context, original delivery.ExportRecord, actor int64, snapshot delivery.Snapshot) (delivery.ExportTask, error) {
	w.repo.retries++
	w.repo.retrySnapshot = snapshot
	task := original.Task
	task.ID++
	task.RetryCount = original.Task.RetryCount + 1
	task.Status = "queued"
	task.InitiatedBy = actor
	task.ArtifactAssetID = nil
	return task, nil
}
func TestExportRetryHTTPReadsCurrentSavedInputAndReturnsNewAttempt(t *testing.T) {
	router, repo, access, store := newExportAPI(t, iam.Account{ID: exportAPIActorID}, iam.Export)
	repo.record.Task.Status = "failed"
	repo.record.Task.Format = "zip"
	repo.record.Task.Mode = "proofread_only"
	repo.record.Task.ScopePageID = new(int64(71))
	repo.record.Task.ArtifactAssetID = nil
	repo.record.Snapshot = delivery.Snapshot{Project: delivery.SnapshotProject{ID: 31, Name: "frozen chapter"}, Pages: []delivery.ExportPage{{Path: "frozen.png"}}, Output: &delivery.ObjectRef{Path: "private-output-of-A"}}
	out := exportAPICall(router, "POST", "/api/exports/"+strconv.FormatInt(exportAPITaskID, 10)+"/retry", "", "retry-key")
	if out.Code != 202 || repo.retries != 1 || repo.transactions != 1 || repo.projectID != exportAPIProjectID || repo.record.Task.Status != "failed" || store.signed != 0 {
		t.Fatal("retry did not re-read saved input or touched storage", out.Code, out.Body.String(), repo)
	}
	if access.resolves != 1 || access.grants != 1 || access.resource.ID != exportAPIProjectID {
		t.Fatal("retry bypassed actual project authorization", access)
	}
	var task map[string]any
	if err := json.Unmarshal(out.Body.Bytes(), &task); err != nil {
		t.Fatal(err)
	}
	if task["id"] != strconv.FormatInt(exportAPITaskID+1, 10) || task["retry_count"] != float64(1) || task["status"] != "queued" || task["scope_page_id"] != "71" || task["format"] != "zip" || task["mode"] != "proofread_only" {
		t.Fatal("retry lost lineage or saved scope", task)
	}
	if repo.retrySnapshot.Project.Name != "current chapter" || len(repo.retrySnapshot.Pages) != 1 || repo.retrySnapshot.Pages[0].Path != "current.png" || repo.retrySnapshot.Output == nil || repo.retrySnapshot.Output.Path == "private-output-of-A" {
		t.Fatal("retry reused the old frozen snapshot or output path", repo.retrySnapshot)
	}
	if repo.record.Snapshot.Project.Name != "frozen chapter" || repo.record.Snapshot.Pages[0].Path != "frozen.png" {
		t.Fatal("retry mutated the original frozen receipt")
	}
	if strings.Contains(out.Body.String(), "private-") || strings.Contains(out.Body.String(), "frozen.png") || strings.Contains(out.Body.String(), "current.png") {
		t.Fatal("retry exposed private or refreshed snapshot content", out.Body.String())
	}
	for _, tc := range []struct {
		actor              int64
		permission, status string
		want               int
	}{{52, iam.Export, "failed", 403}, {exportAPIActorID, iam.ReadPage, "failed", 403}, {exportAPIActorID, iam.Export, "succeeded", 409}} {
		router, repo, _, _ := newExportAPI(t, iam.Account{ID: tc.actor}, tc.permission)
		repo.record.Task.Status = tc.status
		out := exportAPICall(router, "POST", "/api/exports/"+strconv.FormatInt(exportAPITaskID, 10)+"/retry", "", "retry-key")
		if out.Code != tc.want || repo.retries != 0 {
			t.Fatal("rejected retry reached new attempt", tc, out.Code, out.Body.String())
		}
	}
}

func mustExportTaskService(t *testing.T, repo *exportAPIRepository) *tasks.Service {
	t.Helper()
	s, err := tasks.NewService(repo, exportTaskController{})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

type exportTaskController struct{ tasks.Controller }
