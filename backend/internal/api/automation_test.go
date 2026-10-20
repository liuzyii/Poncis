package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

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

func TestAutomationEntryUsesOneActualScopeAndCapabilitySnapshot(t *testing.T) {
	gin.SetMode(gin.ReleaseMode)
	service, err := automation.NewService(&automationReadFixture{}, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	rows := []struct {
		method      string
		path        string
		permissions []string
	}{
		{"POST", "/pages/:id/analysis", []string{iam.Prefill, iam.ReadPage, iam.EditSource}},
		{"POST", "/projects/:id/analysis", []string{iam.Prefill, iam.ReadPage, iam.EditSource}},
		{"POST", "/pages/:id/prefill", []string{iam.Prefill, iam.ReadPage, iam.EditTranslation}},
		{"POST", "/projects/:id/prefill", []string{iam.Prefill, iam.ReadPage, iam.EditTranslation}},
		{"POST", "/projects/:id/extract-terms", []string{iam.ManageProject, iam.ReadPage}},
		{"POST", "/projects/:id/extracted-terms/apply", []string{iam.ManageProject, iam.ReadPage}},
		{"GET", "/analysis-tasks/:id", []string{iam.ReadPage}},
		{"GET", "/prefill-tasks/:id", []string{iam.ReadPage}},
		{"POST", "/analysis-tasks/:id/cancel", []string{iam.Prefill, iam.ReadPage}},
		{"POST", "/analysis-tasks/:id/retry", []string{iam.Prefill, iam.ReadPage, iam.EditSource}},
		{"POST", "/prefill-tasks/:id/cancel", []string{iam.Prefill, iam.ReadPage}},
		{"POST", "/prefill-tasks/:id/retry", []string{iam.Prefill, iam.ReadPage, iam.EditTranslation}},
	}
	for _, row := range rows {
		t.Run(row.method+row.path, func(t *testing.T) {
			fixture := &automationAccessFixture{permissions: row.permissions}
			access, err := iam.NewAccessService(fixture)
			if err != nil {
				t.Fatal(err)
			}
			a := &API{Dependencies: Dependencies{Access: access, Automation: service}}
			router := gin.New()
			router.Handle(row.method, "/api"+row.path, func(c *gin.Context) {
				c.Set("actor", iam.Account{ID: 410349263})
				handled, err := a.authorizeAutomation(c)
				if !handled {
					t.Fatal("unhandled automation route")
				}
				if err != nil {
					a.fail(c, err)
					return
				}
				switch {
				case strings.HasPrefix(row.path, "/analysis-tasks/"):
					value, _ := c.Get("automationAnalysis")
					task, ok := value.(automation.AnalysisTask)
					if !ok || task.ID != 3156543011 || task.ProjectID != 2458445621 {
						t.Fatal("resolved analysis task missing from handler context", value)
					}
				case strings.HasPrefix(row.path, "/prefill-tasks/"):
					value, _ := c.Get("automationPrefill")
					task, ok := value.(automation.PrefillTask)
					if !ok || task.ID != 4098394220 || task.ProjectID != 2458445621 {
						t.Fatal("resolved prefill task missing from handler context", value)
					}
				default:
					value, _ := c.Get("automationEntry")
					entry, ok := value.(automationEntry)
					if !ok || entry.ProjectID != 2458445621 || entry.Admission.Actor.ID != 410349263 {
						t.Fatal("invented request scope", entry)
					}
					if strings.HasPrefix(row.path, "/pages/") {
						if entry.PageID == nil || *entry.PageID != 1873661890 {
							t.Fatal("page admission lost its requested page", entry)
						}
					} else if entry.PageID != nil {
						t.Fatal("project admission invented a page restriction", entry)
					}
				}
				c.Status(204)
			})
			call := func() *httptest.ResponseRecorder {
				out := httptest.NewRecorder()
				id := int64(1873661890)
				if strings.HasPrefix(row.path, "/projects/") {
					id = 2458445621
				}
				router.ServeHTTP(out, httptest.NewRequest(row.method, "/api"+strings.ReplaceAll(row.path, ":id", strconv.FormatInt(id, 10)), nil))
				return out
			}
			out := call()
			if out.Code != 204 || fixture.resolves != 1 || fixture.reads != 1 {
				t.Fatal("authorization was duplicated or failed", out.Code, fixture)
			}
			if strings.Contains(row.path, "-tasks/") && fixture.resource.ID != 2458445621 {
				t.Fatal("task ID used as project", fixture.resource)
			}
			fixture.permissions = nil
			out = call()
			if out.Code != 403 || fixture.reads != 2 {
				t.Fatal("new request missed revoked permission", out.Code, fixture)
			}
			if strings.HasSuffix(row.path, "/analysis") || strings.HasSuffix(row.path, "/prefill") || strings.HasSuffix(row.path, "/extract-terms") {
				fixture.permissions = []string{iam.Prefill, iam.ManageProject}
				if out = call(); out.Code != 403 {
					t.Fatal("model admission without original read permission", out.Code)
				}
			}
			if strings.HasSuffix(row.path, "/retry") {
				for _, permissions := range [][]string{{iam.Prefill, iam.ReadPage}, {iam.Prefill, iam.EditSource, iam.EditTranslation}} {
					fixture.permissions = permissions
					before := fixture.reads
					if out = call(); out.Code != 403 || fixture.reads != before+1 {
						t.Fatal("retry admitted after write/read authority was revoked, or reread roles", out.Code, fixture)
					}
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

func (f *pagePrefillRouteFixture) Within(ctx context.Context, _ int64, apply func(automation.Writer) error) error {
	return apply(f)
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
func (*pagePrefillRouteFixture) LoadForSource(context.Context, int64) (editing.Pair, error) {
	return editing.Pair{}, nil
}
func (*pagePrefillRouteFixture) CaptureContext(context.Context, int64, int64) (automation.TranslationContext, []automation.TermReference, error) {
	return automation.TranslationContext{}, nil, nil
}
func (*pagePrefillRouteFixture) CreateTask(context.Context, int64, int64, automation.Input) (automation.PrefillTask, error) {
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

func (noopPrefillSource) Result(_ context.Context, id, actor int64) (automation.PrefillTask, bool, error) {
	return automation.PrefillTask{Base: tasks.Base{ID: id, InitiatedBy: actor, Status: "succeeded"}}, true, nil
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
			a.respond(200, a.startPrefill)(c)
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

func TestAutomationPublicTaskDTOExposesReviewResultAndExcludesPrivateMetadata(t *testing.T) {
	result := automation.ModelResult{Items: []automation.Item{{ItemKey: "review-output"}}}
	analysis := automation.AnalysisTask{Base: tasks.Base{ID: int64(3826002220)},
		PageID:   int64(224466),
		Mode:     "text",
		Snapshot: automation.AnalysisSnapshot{PageID: int64(224466), AssetID: int64(256117861)},
		Result:   &result}
	prefill := automation.PrefillTask{Base: tasks.Base{ID: int64(4111221743)},
		PageID: int64(224466),
		Input:  automation.Input{AssetID: int64(256117861)},
		Result: &result}
	for _, value := range []any{analysisDTO(analysis), prefillDTO(prefill)} {
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), "private-") || strings.Contains(string(raw), "model_request") || strings.Contains(string(raw), "snapshot") {
			t.Fatal("private inference state leaked", string(raw))
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(raw, &fields); err != nil {
			t.Fatal(err)
		}
		for _, private := range []string{"input", "metadata"} {
			if _, exists := fields[private]; exists {
				t.Fatal("private inference field leaked", private, string(raw))
			}
		}
		for _, public := range []string{"result", "captured_sources", "page_id"} {
			if _, exists := fields[public]; !exists {
				t.Fatal("missing review field", public, string(raw))
			}
		}
		for _, removed := range []string{"source_set_version", "file_id", "file_version_id"} {
			if _, exists := fields[removed]; exists {
				t.Fatal("removed task field exposed", removed, string(raw))
			}
		}
		if string(fields["page_id"]) != `"224466"` {
			t.Fatal("task did not expose its page as a top-level string ID", string(raw))
		}
	}
	if raw, err := json.Marshal(analysisDTO(analysis)); err != nil {
		t.Fatal(err)
	} else if strings.Contains(string(raw), `"arguments"`) || !strings.Contains(string(raw), `"page_id":"224466"`) {
		t.Fatal("analysis exposed an obsolete mode or lost its page baseline", string(raw))
	} else {
		var fields map[string]json.RawMessage
		if err = json.Unmarshal(raw, &fields); err != nil {
			t.Fatal(err)
		}
		for _, removed := range []string{"skipped_count", "error"} {
			if _, exists := fields[removed]; exists {
				t.Fatal("removed analysis field exposed", removed, string(raw))
			}
		}
	}
}

func TestPrefillReviewDTOKeepsStringIDsAndCapturedTranslationBaseline(t *testing.T) {
	const sourceID = int64(9007199254740993)
	value := prefillDTO(automation.PrefillTask{
		Input: automation.Input{Sources: []automation.SourceInput{{Source: editing.Source{ID: sourceID}, Current: &automation.CurrentText{ID: sourceID + 2, Content: "当前译文"}}}},
	})
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{`"9007199254740993":{"id":"9007199254740995","content":"当前译文"}`, `"captured_sources":[{"id":"9007199254740993"`} {
		if !strings.Contains(string(raw), expected) {
			t.Fatal("review lost captured baseline or ID precision", expected, string(raw))
		}
	}
}

func TestAutomationResultDTOHasNoReviewState(t *testing.T) {
	result := &automation.ModelResult{Items: []automation.Item{{ItemKey: "first"}, {ItemKey: "second"}}}
	for _, value := range []any{analysisDTO(automation.AnalysisTask{Base: tasks.Base{Status: "succeeded"},
		Result: result}), prefillDTO(automation.PrefillTask{Base: tasks.Base{Status: "succeeded"},
		Result: result})} {
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), `"status":"succeeded"`) || !strings.Contains(string(raw), `"item_key":"second"`) || strings.Contains(string(raw), "applied_items") || strings.Contains(string(raw), "resolved_item_keys") {
			t.Fatal(string(raw))
		}
	}
}

type prefillResultFixture struct {
	task      automation.PrefillTask
	available bool
	err       error
	reads     int
}

func (f *prefillResultFixture) Result(context.Context, int64, int64) (automation.PrefillTask, bool, error) {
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
			cache := &prefillResultFixture{available: row.cached, task: automation.PrefillTask{PageID: 19, Input: automation.Input{PageID: 19}, Result: result}}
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
			raw, err := json.Marshal(out)
			if err != nil {
				t.Fatal(err)
			}
			var fields map[string]json.RawMessage
			if err = json.Unmarshal(raw, &fields); err != nil {
				t.Fatal(err)
			}
			for _, removed := range []string{"retain_result", "input_json", "result_json", "filled_count", "skipped_count", "attempt", "model_request_metadata", "error", "request_key", "file_id", "source_set_version"} {
				if _, ok := fields[removed]; ok {
					t.Fatal("removed prefill field exposed", removed, string(raw))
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
	a.respond(200, a.readPrefill)(c)
	if recorder.Code != 503 || !strings.Contains(recorder.Body.String(), "unavailable") {
		t.Fatal(recorder.Code, recorder.Body.String())
	}
}
