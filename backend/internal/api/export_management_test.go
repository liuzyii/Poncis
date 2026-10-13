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
)

const (
	exportAPIProjectID int64 = 31
	exportAPITargetID  int64 = 61
	exportAPIActorID   int64 = 51
	exportAPITaskID    int64 = 9007199254741001
	exportAPIAssetID   int64 = 9007199254741002
)

func unusedExportBuffer() (delivery.ArtifactBuffer, error) {
	return nil, errors.New("HTTP entry tests do not execute export workers")
}

type exportAPIRepository struct {
	delivery.ExportRepository
	delivery.AssetRepository
	record       delivery.ExportRecord
	asset        delivery.Asset
	query        delivery.ExportListQuery
	page         biz.PageResult[delivery.ExportListItem]
	listCalls    int
	transactions int
	actorID      int64
	input        delivery.ExportInput
	projectID    int64
	targetID     int64
	queued       int
	removed      int
	locked       []string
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

type exportAPIWriter struct {
	delivery.ExportWriter
	repo *exportAPIRepository
}

func (w *exportAPIWriter) Operation(_ context.Context, _ int64, _ int64, key string, _ delivery.ExportInput, run func() (int64, error)) (int64, error) {
	if key == "" || len(key) > 200 {
		return 0, &biz.Error{Code: biz.CodeInvalid, Message: "Idempotency-Key required (maximum 200 bytes)"}
	}
	return run()
}
func (w *exportAPIWriter) Freeze(_ context.Context, projectID int64, _ delivery.ExportInput) (delivery.Snapshot, error) {
	w.repo.projectID = projectID
	return delivery.Snapshot{Project: delivery.SnapshotProject{ID: projectID, TargetID: exportAPITargetID}}, nil
}
func (w *exportAPIWriter) CreateExport(_ context.Context, projectID, actorID int64, _ string, input delivery.ExportInput, snapshot delivery.Snapshot) (delivery.ExportTask, error) {
	w.repo.input, w.repo.targetID = input, snapshot.Project.TargetID
	w.repo.record = delivery.ExportRecord{Task: delivery.ExportTask{ID: exportAPITaskID, ProjectID: projectID, TargetID: snapshot.Project.TargetID, CreatedBy: actorID, ScopeFileID: input.ScopeFileID, Mode: input.Mode, Format: input.Format, Status: "queued"}, Snapshot: snapshot}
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
		record: delivery.ExportRecord{Task: delivery.ExportTask{ID: exportAPITaskID, ProjectID: exportAPIProjectID, TargetID: exportAPITargetID, CreatedBy: exportAPIActorID, Status: "succeeded", ArtifactAssetID: new(exportAPIAssetID)}, Snapshot: delivery.Snapshot{Files: []delivery.ExportFile{}, Warnings: []delivery.Warning{}}},
		asset:  delivery.Asset{ID: exportAPIAssetID, ProjectID: new(exportAPIProjectID), Purpose: "export", Name: "作品.zip", DisplayName: "用户展示名", Status: "ready", AccessState: "open", Location: delivery.ObjectRef{Path: "private-artifact-path"}},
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
	a := &API{Dependencies: Dependencies{DeliveryAssets: assets, DeliveryExports: exports, Access: access}}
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
			router, repo, access, _ := newExportAPI(t, actor, iam.ReadFile)
			repo.page = biz.PageResult[delivery.ExportListItem]{Items: []delivery.ExportListItem{
				{Task: repo.record.Task, ProjectName: "作品", ProjectSetName: "项目集", CreatedByName: "其他成员", ArtifactName: new("作品.zip"), SizeBytes: new(int64(2048)), Available: true},
			}, NextCursor: exportAPITaskID}
			repo.page.Items[0].Task.CreatedBy = 52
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
			if len(rows) != 1 || len(rows[0]) != 15 || rows[0]["id"] != strconv.FormatInt(exportAPITaskID, 10) || rows[0]["created_by"] != "52" || rows[0]["size_bytes"] != float64(2048) || rows[0]["available"] != true {
				t.Fatal("shared list DTO", rows)
			}
			if strings.Contains(out.Body.String(), "private-") || strings.Contains(out.Body.String(), "request_key") {
				t.Fatal("private export data leaked", out.Body.String())
			}
		})
	}
	router, repo, _, _ := newExportAPI(t, iam.Account{ID: exportAPIActorID}, iam.ReadFile)
	out := exportAPICall(router, "GET", "/api/projects/31/exports", "", "")
	if out.Code != 200 || strings.TrimSpace(out.Body.String()) != "[]" || out.Header().Get("X-Next-Cursor") != "" || repo.query.Page.Limit != 200 {
		t.Fatal("empty/final page contract", out.Code, out.Body.String(), repo.query)
	}
}

func TestExportListRejectsInvalidOrAmbiguousParameters(t *testing.T) {
	for _, query := range []string{"after=0", "after=invalid", "after=9223372036854775808", "after=1&after=2", "limit=0", "limit=501", "limit=x", "limit=1&limit=2"} {
		t.Run(query, func(t *testing.T) {
			router, repo, _, _ := newExportAPI(t, iam.Account{ID: exportAPIActorID}, iam.ReadFile)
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
			router, repo, access, _ := newExportAPI(t, iam.Account{ID: exportAPIActorID}, iam.ReadFile)
			out := exportAPICall(router, "GET", "/api/projects/"+id+"/exports", "", "")
			if out.Code != 400 || repo.listCalls != 0 || access.resolves != 0 {
				t.Fatal("invalid path project reached authorization/repository", out.Code, repo.listCalls, access.resolves)
			}
		})
	}
}

func TestExportListHasOnlyAProjectEntry(t *testing.T) {
	router, repo, access, _ := newExportAPI(t, iam.Account{ID: exportAPIActorID}, iam.ReadFile)
	out := exportAPICall(router, "GET", "/api/teams/91/exports", "", "")
	if out.Code != 404 || repo.listCalls != 0 || access.resolves != 0 {
		t.Fatal("obsolete team export entry remains", out.Code, repo.listCalls, access.resolves)
	}
	out = exportAPICall(router, "GET", "/api/projects/31/exports?project_id=32", "", "")
	if out.Code != 200 || repo.query.ProjectID != exportAPIProjectID || access.resource != (iam.Resource{Kind: iam.ResourceProject, ID: exportAPIProjectID}) {
		t.Fatal("query redirected the project export scope", out.Code, repo.query, access.resource)
	}
}

func TestExportCreationResolvesTargetOnServerAndRejectsOldInput(t *testing.T) {
	for _, tc := range []struct {
		name, body, key, mode, format string
		scope                         *int64
		status                        int
	}{
		{name: "defaults", body: `{}`, key: "request", mode: "draft", format: "labelplus", status: 202},
		{name: "zip scope", body: `{"format":"zip","mode":"selected_only","scope_file_id":"71"}`, key: "request", mode: "selected_only", format: "zip", scope: new(int64(71)), status: 202},
		{name: "labelplus", body: `{"format":"labelplus","mode":"draft"}`, key: "request", mode: "draft", format: "labelplus", status: 202},
		{name: "old target", body: `{"target_id":"61"}`, key: "request", status: 400},
		{name: "old target null", body: `{"target_id":null}`, key: "request", status: 400},
		{name: "unknown field", body: `{"created_by":"52"}`, key: "request", status: 400},
		{name: "invalid format", body: `{"format":"pdf"}`, key: "request", status: 400},
		{name: "invalid mode", body: `{"mode":"all"}`, key: "request", status: 400},
		{name: "zero scope", body: `{"scope_file_id":"0"}`, key: "request", status: 400},
		{name: "numeric scope", body: `{"scope_file_id":71}`, key: "request", status: 400},
		{name: "null object", body: `null`, key: "request", status: 400},
		{name: "missing key", body: `{}`, status: 400},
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
			if repo.projectID != exportAPIProjectID || repo.actorID != exportAPIActorID || repo.targetID != exportAPITargetID || repo.input.Mode != tc.mode || repo.input.Format != tc.format || repo.queued != 1 {
				t.Fatal("server-resolved export admission", repo)
			}
			if (repo.input.ScopeFileID == nil) != (tc.scope == nil) || (tc.scope != nil && *repo.input.ScopeFileID != *tc.scope) {
				t.Fatal("scope file changed", repo.input)
			}
			if out.Body.String() != `{"task_id":"9007199254741001"}` {
				t.Fatal("task ID lost precision", out.Body.String())
			}
		})
	}
	router, repo, _, _ := newExportAPI(t, iam.Account{ID: exportAPIActorID}, iam.ReadFile)
	out := exportAPICall(router, "POST", "/api/projects/31/exports", `{}`, "request")
	if out.Code != 403 || repo.transactions != 0 {
		t.Fatal("reader created export", out.Code)
	}
}

func TestExportRemovalRetiresArtifactAndRetainsHistory(t *testing.T) {
	for _, tc := range []struct {
		name, status, permission string
		owner                    int64
		admin                    bool
		code                     int
	}{
		{name: "creator", status: "succeeded", owner: exportAPIActorID, permission: iam.Export, code: 204},
		{name: "site administrator", status: "succeeded", owner: 52, admin: true, permission: iam.ReadFile, code: 204},
		{name: "other team exporter", status: "succeeded", owner: 52, permission: iam.Export, code: 403},
		{name: "creator reader only", status: "succeeded", owner: exportAPIActorID, permission: iam.ReadFile, code: 403},
		{name: "queued", status: "queued", owner: exportAPIActorID, permission: iam.Export, code: 409},
		{name: "running", status: "running", owner: exportAPIActorID, permission: iam.Export, code: 409},
		{name: "failed", status: "failed", owner: exportAPIActorID, permission: iam.Export, code: 409},
		{name: "cancelled", status: "cancelled", owner: exportAPIActorID, permission: iam.Export, code: 409},
	} {
		t.Run(tc.name, func(t *testing.T) {
			router, repo, access, _ := newExportAPI(t, iam.Account{ID: exportAPIActorID, Admin: tc.admin}, tc.permission)
			repo.record.Task.Status, repo.record.Task.CreatedBy = tc.status, tc.owner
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
			if out.Body.Len() != 0 || repo.removed != 1 || repo.actorID != exportAPIActorID || strings.Join(repo.locked, ",") != "project,export" {
				t.Fatal("removal response/transaction", out.Body.String(), repo.locked)
			}
			if repo.record.Task.Status != "succeeded" || repo.record.Task.ArtifactAssetID == nil || repo.asset.Status != "archived" {
				t.Fatal("removal lost history or retained artifact", repo.record.Task, repo.asset)
			}
		})
	}
}

func TestExportReaderDownloadsAnotherMembersArtifact(t *testing.T) {
	router, repo, access, store := newExportAPI(t, iam.Account{ID: exportAPIActorID}, iam.ReadFile)
	repo.record.Task.CreatedBy = 52
	out := exportAPICall(router, "GET", "/api/exports/9007199254741001", "", "")
	if out.Code != 200 || access.grants != 1 || !strings.Contains(out.Body.String(), `"created_by":"52"`) {
		t.Fatal("reader cannot inspect shared export", out.Code, out.Body.String())
	}
	out = exportAPICall(router, "GET", "/api/assets/9007199254741002/access?variant=download", "", "")
	if out.Code != 200 || access.grants != 2 || store.signed != 1 || store.options.DownloadName != "作品.zip" || store.options.TTL != 15*time.Minute || store.location != repo.asset.Location {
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
