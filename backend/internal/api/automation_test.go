package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"poncis/backend/internal/biz/automation"
	"poncis/backend/internal/biz/editing"
	"poncis/backend/internal/biz/iam"
	"poncis/backend/internal/biz/tasks"
	"poncis/backend/internal/biz/terminology"
)

type automationAccessFixture struct {
	permissions []string
	resolves    int
	reads       int
	resource    iam.Resource
}

func TestExtractionDistinguishesFormalAndUnconfirmedReferences(t *testing.T) {
	out := extractionDTO(automation.TermExtractionResult{
		Conflicts: []terminology.Conflict{
			{Source: "formal", Existing: "标准", Proposed: "正文用词"},
			{Source: "pending", Existing: "未确认", Proposed: "其他用词"},
		},
		UnconfirmedSources: []string{"pending"},
	})
	raw, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	var payload struct {
		Conflicts []map[string]any `json:"conflicts"`
	}
	if err = json.Unmarshal(raw, &payload); err != nil {
		t.Fatal(err)
	}
	if _, present := payload.Conflicts[0]["unconfirmed"]; present || payload.Conflicts[1]["unconfirmed"] != true {
		t.Fatal("formal terminology and unconfirmed references became indistinguishable", string(raw))
	}
}

func (f *automationAccessFixture) Resolve(_ context.Context, value iam.Resource) (iam.Scope, error) {
	f.resolves++
	f.resource = value
	return iam.Scope{Kind: "project", ID: 2458445621}, nil
}

func (f *automationAccessFixture) Grants(context.Context, int64, iam.Scope) (iam.GrantSnapshot, error) {
	f.reads++
	return iam.GrantSnapshot{Direct: iam.Grant{Exists: true, Active: true, Permissions: f.permissions}, Team: iam.Grant{Exists: true, Active: true}}, nil
}

type automationReadFixture struct {
	automation.Repository
}

func (f *automationReadFixture) Task(context.Context, int64) (automation.PrefillTask, error) {
	return automation.PrefillTask{Base: tasks.Base{ID: 4098394220, ProjectID: 2458445621, Status: "queued"},
		Input: automation.Input{AssetID: 3395841544}}, nil
}
func (*automationReadFixture) Analysis(context.Context, int64) (automation.AnalysisTask, error) {
	return automation.AnalysisTask{Base: tasks.Base{ID: 3156543011, ProjectID: 2458445621, Status: "queued"},
		Snapshot: automation.AnalysisSnapshot{AssetID: 3395841544}}, nil
}

func TestAutomationRoutesRequireCurrentReadAndWritePermissions(t *testing.T) {
	gin.SetMode(gin.ReleaseMode)
	service, err := automation.NewService(&automationReadFixture{}, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct {
		method, path string
		permissions  []string
	}{
		{"POST", "/pages/1873661890/analysis", []string{iam.Prefill, iam.ReadPage, iam.EditSource}},
		{"POST", "/projects/2458445621/analysis", []string{iam.Prefill, iam.ReadPage, iam.EditSource}},
		{"POST", "/pages/1873661890/prefill", []string{iam.Prefill, iam.ReadPage, iam.EditTranslation}},
		{"POST", "/projects/2458445621/prefill", []string{iam.Prefill, iam.ReadPage, iam.EditTranslation}},
		{"POST", "/projects/2458445621/extract-terms", []string{iam.ManageProject, iam.ReadPage}},
		{"POST", "/projects/2458445621/extracted-terms/apply", []string{iam.ManageProject, iam.ReadPage}},
		{"GET", "/analysis-tasks/3156543011", []string{iam.ReadPage}},
		{"GET", "/prefill-tasks/4098394220", []string{iam.ReadPage}},
		{"POST", "/analysis-tasks/3156543011/cancel", []string{iam.Prefill, iam.ReadPage}},
		{"POST", "/analysis-tasks/3156543011/retry", []string{iam.Prefill, iam.ReadPage, iam.EditSource}},
		{"POST", "/prefill-tasks/4098394220/cancel", []string{iam.Prefill, iam.ReadPage}},
		{"POST", "/prefill-tasks/4098394220/retry", []string{iam.Prefill, iam.ReadPage, iam.EditTranslation}},
	} {
		t.Run(row.method+row.path, func(t *testing.T) {
			fixture := &automationAccessFixture{}
			access, err := iam.NewAccessService(fixture)
			if err != nil {
				t.Fatal(err)
			}
			a := &API{Dependencies: Dependencies{Access: access, Automation: service}}
			router := gin.New()
			group := router.Group("/api", func(c *gin.Context) { c.Set("actor", iam.Account{ID: 410349263}) })
			a.registerAutomation(group)
			for missing := range row.permissions {
				fixture.permissions = append(append([]string{}, row.permissions[:missing]...), row.permissions[missing+1:]...)
				before := fixture.reads
				out := httptest.NewRecorder()
				router.ServeHTTP(out, httptest.NewRequest(row.method, "/api"+row.path, strings.NewReader(`{}`)))
				if out.Code != 403 || fixture.reads != before+1 {
					t.Fatalf("missing %s reached automation: %d %s", row.permissions[missing], out.Code, out.Body.String())
				}
				if strings.Contains(row.path, "-tasks/") && fixture.resource.ID != 2458445621 {
					t.Fatal("task permission used the task ID as its project", fixture.resource)
				}
			}
		})
	}
}

// A consumed claim must not run inference again; the page route still enters execution.
type pagePrefillRouteFixture struct {
	automation.Repository
	automation.Writer
	claimed bool
	pageID  int64
}

func (f *pagePrefillRouteFixture) Within(ctx context.Context, apply func(automation.Writer) error) error {
	return apply(f)
}
func (*pagePrefillRouteFixture) LockProject(context.Context, int64) (bool, error) {
	return false, nil
}
func (f *pagePrefillRouteFixture) LanguagePair(context.Context, int64) (automation.LanguagePair, error) {
	return automation.LanguagePair{Source: "ja", Target: "zh-TW"}, nil
}
func (f *pagePrefillRouteFixture) Pages(_ context.Context, _ int64, id *int64) ([]editing.Page, error) {
	f.pageID = *id
	return []editing.Page{{ID: *id, ProjectID: 2, Kind: "text"}}, nil
}
func (f *pagePrefillRouteFixture) LockPage(context.Context, int64) (editing.PageState, error) {
	return editing.PageState{Page: editing.Page{ID: f.pageID, ProjectID: 2, Kind: "text"}}, nil
}
func (*pagePrefillRouteFixture) LiveSources(context.Context, int64) ([]editing.Source, error) {
	return []editing.Source{{ID: 6, Raw: "原文", Requirement: "required"}}, nil
}
func (*pagePrefillRouteFixture) CaptureContext(context.Context, int64, int64) (automation.TranslationContext, []automation.TermReference, error) {
	return automation.TranslationContext{}, nil, nil
}
func (*pagePrefillRouteFixture) CreateTask(context.Context, int64, int64, int64, int) (automation.PrefillTask, error) {
	return automation.PrefillTask{Base: tasks.Base{ID: 30}}, nil
}
func (*pagePrefillRouteFixture) EnqueueTaskBatch(context.Context, []int64) error    { return nil }
func (*pagePrefillRouteFixture) Notify(context.Context, int64, int64, string) error { return nil }
func (*pagePrefillRouteFixture) RecordWorkRun(context.Context, tasks.Record) (int64, error) {
	return 31, nil
}
func (f *pagePrefillRouteFixture) ClaimTask(context.Context, int64) (automation.PrefillTask, bool, error) {
	f.claimed = true
	return automation.PrefillTask{}, false, nil
}
func (*pagePrefillRouteFixture) Task(context.Context, int64) (automation.PrefillTask, error) {
	return automation.PrefillTask{Base: tasks.Base{ID: 30, Status: "succeeded"},
		PageID: 1}, nil
}

type noopPrefillSource struct{}

func (noopPrefillSource) Result(_ context.Context, meta tasks.Metadata) (automation.PrefillTask, bool, error) {
	meta.Status = "succeeded"
	return automation.PrefillTask{Base: meta}, true, nil
}
func (noopPrefillSource) Subscribe(int64, int64) (<-chan automation.PrefillTask, func()) {
	ch := make(chan automation.PrefillTask)
	return ch, func() { close(ch) }
}

type noopPrefillResults struct{}

func (noopPrefillResults) Store(context.Context, automation.PrefillTask) error { return nil }

type unusedTranslationGenerator struct{}

func (unusedTranslationGenerator) GenerateTranslations(context.Context, automation.TranslationInput) (automation.ModelResult, automation.ModelMetadata, error) {
	panic("completed receipt must not run inference again")
}

func TestPagePrefillWaitsForTerminalReceiptAndRejectsConflictingRouteScope(t *testing.T) {
	for _, entryPage := range []*int64{nil, new(int64(1))} {
		f := &pagePrefillRouteFixture{}
		s, _ := automation.NewService(f, nil, nil, unusedTranslationGenerator{}, automation.ResultStores{Prefill: noopPrefillResults{}})
		a := &API{Dependencies: Dependencies{Automation: s, PrefillResults: noopPrefillSource{}}}
		router := gin.New()
		router.POST("/prefill", func(c *gin.Context) {
			c.Set("automationEntry", automationEntry{ProjectID: 2, PageID: entryPage, Admission: automation.Admission{CanEditTranslation: true}})
			a.publicResponse(200, a.startPrefill)(c)
		})
		out := httptest.NewRecorder()
		request := httptest.NewRequest("POST", "/prefill", strings.NewReader(`{"scope_page_id":"1"}`))
		request.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(out, request)
		if out.Code != 200 || !strings.Contains(out.Body.String(), `"status":"succeeded"`) || strings.Contains(out.Body.String(), `"task_ids"`) {
			t.Fatal("page admission did not wait for its terminal receipt", out.Code, out.Body.String())
		}
		if entryPage != nil {
			f.claimed = false
			out = httptest.NewRecorder()
			request = httptest.NewRequest("POST", "/prefill", strings.NewReader(`{"scope_page_id":"2"}`))
			request.Header.Set("Content-Type", "application/json")
			router.ServeHTTP(out, request)
			if out.Code != 400 || f.claimed {
				t.Fatal("conflicting body page overrode page route", out.Code, out.Body.String())
			}
		}
	}
}

func TestReadAnalysisRequiresARetainedOwnerResult(t *testing.T) {
	result := &automation.ModelResult{Items: []automation.Item{{ItemKey: "stale"}}}
	api := &API{Dependencies: Dependencies{}}
	for _, actorID := range []int64{7, 8} {
		ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
		ctx.Set("actor", iam.Account{ID: actorID})
		ctx.Set("automationAnalysis", automation.AnalysisTask{Base: tasks.Base{ID: 3, InitiatedBy: 7, Status: "succeeded"},
			PageID:   11,
			Mode:     "text",
			Snapshot: automation.AnalysisSnapshot{PageID: 11},
			Result:   result})
		value, err := api.readAnalysis(ctx)
		if err != nil {
			t.Fatal(err)
		}
		out := value.(analysisResponse)
		// A successful receipt is not a retained body: without the transport the captured sources
		// cannot be invented from stale in-memory task state. The durable page identity remains.
		if out.Result != nil || out.PageID != 11 || len(out.CapturedSources) != 0 {
			t.Fatal("analysis read republished a result without its retained body", out)
		}
	}
}

func TestTermTaskResponseKeepsFlatLifecycleAndPrivateResult(t *testing.T) {
	stamp := time.Date(2026, 10, 21, 0, 0, 0, 0, time.UTC)
	for _, actorID := range []int64{7, 8} {
		task := automation.TermTask{Base: tasks.Base{ID: 9007199254740993, ProjectID: 2, InitiatedBy: 7,
			Status: tasks.StatusSucceeded, QueuedAt: stamp}, GroupID: 3, Result: &automation.TermExtractionResult{}}
		want := map[string]string{"id": `"9007199254740993"`, "project_id": `"2"`, "group_id": `"3"`,
			"queued_at": `"2026-10-21T00:00:00Z"`, "retry_count": "0", "storage_bytes": "0", "started_at": "null", "finished_at": "null"}
		if actorID == 8 {
			task.RetryCount, task.StorageBytes, task.StartedAt, task.FinishedAt, task.SkippedReason = 2, 64, &stamp, &stamp, "empty"
			want["retry_count"], want["storage_bytes"] = "2", "64"
			want["started_at"], want["finished_at"] = want["queued_at"], want["queued_at"]
		}
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Set("actor", iam.Account{ID: actorID})
		c.Set("termTask", task)
		out, err := (&API{}).readTermTask(c)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(out)
		if err != nil {
			t.Fatal(err)
		}
		var body map[string]json.RawMessage
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Fatal(err)
		}
		for field, value := range want {
			if string(body[field]) != value {
				t.Fatalf("flat task field %s changed: %s", field, raw)
			}
		}
		_, hasReason := body["skipped_reason"]
		if hasReason != (actorID == 8) || (string(body["result"]) != "null") != (actorID == 7) {
			t.Fatal("optional reason or private result changed", string(raw))
		}
	}
}

type prefillResultFixture struct {
	task      automation.PrefillTask
	available bool
	err       error
	reads     int
}

func (f *prefillResultFixture) Result(context.Context, tasks.Metadata) (automation.PrefillTask, bool, error) {
	f.reads++
	return f.task, f.available, f.err
}
func (*prefillResultFixture) Subscribe(int64, int64) (<-chan automation.PrefillTask, func()) {
	return make(chan automation.PrefillTask), func() {}
}

func TestReadPrefillUsesOnlyAvailableInitiatorMemoryResult(t *testing.T) {
	result := &automation.ModelResult{Items: []automation.Item{{ItemKey: "ephemeral"}}}
	for _, row := range []struct {
		name       string
		actor      int64
		status     string
		cached     bool
		wantResult bool
		wantReads  int
	}{
		{"initiator memory result", 7, "succeeded", true, true, 1},
		{"expired memory result", 7, "succeeded", false, false, 1},
		{"other reader", 8, "succeeded", true, false, 0},
		{"unfinished task", 7, "running", true, false, 0},
	} {
		t.Run(row.name, func(t *testing.T) {
			const sourceID int64 = 9007199254740993
			cache := &prefillResultFixture{available: row.cached, task: automation.PrefillTask{
				PageID: 19, Result: result, Input: automation.Input{PageID: 19, Sources: []automation.SourceInput{{
					Source: editing.Source{ID: sourceID}, Current: &automation.CurrentText{ID: sourceID + 2, Content: "当前译文"},
				}}},
			}}
			api := &API{Dependencies: Dependencies{PrefillResults: cache}}
			ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
			ctx.Set("actor", iam.Account{ID: row.actor})
			ctx.Request = httptest.NewRequest("GET", "/", nil)
			// A stale loaded value is never accepted as proof that a result still exists.
			ctx.Set("automationPrefill", automation.PrefillTask{Base: tasks.Base{ID: 3, InitiatedBy: 7, Status: row.status},
				PageID: 19,
				Result: result})
			value, err := api.readPrefill(ctx)
			if err != nil {
				t.Fatal(err)
			}
			out := value.(prefillResponse)
			if (out.Result != nil) != row.wantResult || cache.reads != row.wantReads {
				t.Fatal(out, cache.reads)
			}
			if out.PageID != 19 {
				t.Fatal("durable page identity was lost", out)
			}
			if row.wantResult {
				raw, err := json.Marshal(out)
				if err != nil || !strings.Contains(string(raw), `"9007199254740993":{"id":"9007199254740995","content":"当前译文"}`) || !strings.Contains(string(raw), `"captured_sources":[{"id":"9007199254740993"`) {
					t.Fatal("delivered result lost its captured translation baseline or exact source ID", string(raw), err)
				}
			}
		})
	}
}

func TestReadPrefillCacheFailureReturnsUnavailable(t *testing.T) {
	cache := &prefillResultFixture{err: errors.New("synthetic cache outage")}
	a := &API{Dependencies: Dependencies{PrefillResults: cache}}
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest("GET", "/api/prefill-tasks/3", nil)
	c.Set("actor", iam.Account{ID: 7})
	c.Set("automationPrefill", automation.PrefillTask{Base: tasks.Base{ID: 3, InitiatedBy: 7, Status: "succeeded"}})
	a.publicResponse(200, a.readPrefill)(c)
	if recorder.Code != 503 || !strings.Contains(recorder.Body.String(), "unavailable") {
		t.Fatal(recorder.Code, recorder.Body.String())
	}
}
