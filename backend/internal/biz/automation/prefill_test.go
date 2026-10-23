package automation

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/editing"
	"poncis/backend/internal/biz/tasks"
	"reflect"
	"strings"
	"testing"
	"time"
)

type executionFixture struct {
	*workflowFixture
	key         any
	t           *testing.T
	failureErr  error
	failCount   int
	completeErr error
}

func (f *executionFixture) ClaimTask(context.Context, int64) (PrefillTask, bool, error) {
	if f.task.Status != "queued" {
		return PrefillTask{}, false, nil
	}
	f.task.Status = "running"
	return f.task, true, nil
}
func (f *executionFixture) Within(ctx context.Context, run func(Writer) error) error {
	before, finishes := f.task, f.finishes
	err := run(f)
	if err != nil {
		f.task, f.finishes = before, finishes
	}
	return err
}
func (f *executionFixture) CompleteTask(ctx context.Context, task PrefillTask) (PrefillTask, error) {
	f.checkReceipt(ctx)
	if f.completeErr != nil {
		return PrefillTask{}, f.completeErr
	}
	return f.workflowFixture.CompleteTask(ctx, task)
}
func (f *executionFixture) checkReceipt(ctx context.Context) {
	f.t.Helper()
	deadline, ok := ctx.Deadline()
	if ctx.Err() != nil || !ok || time.Until(deadline) <= 0 || time.Until(deadline) > 5*time.Second || ctx.Value(f.key) != "request value" {
		f.t.Fatal("execution receipt lost its bounded live context or request values")
	}
}
func (f *executionFixture) FailTask(ctx context.Context, expected tasks.Metadata) (bool, error) {
	f.checkReceipt(ctx)
	f.failCount++
	if (f.task.Status != "running" && f.task.Status != "queued") || !f.task.Metadata().SameIdentity(expected) {
		return false, f.failureErr
	}
	f.task.Status = "failed"
	return true, f.failureErr
}
func newExecutionFixture(t *testing.T) *executionFixture {
	return &executionFixture{t: t, key: new(int), workflowFixture: &workflowFixture{page: admittedPage(),
		sources: []editing.Source{{ID: 6, Raw: "saved original", Requirement: "required"}},
		task: PrefillTask{Base: tasks.Base{ID: 30, ProjectID: 2, InitiatedBy: 9, Status: "queued", QueuedAt: time.UnixMilli(1)},
			PageID: 1}}}
}

// captureLogs swaps the process default logger for one sequential test and restores it afterwards.
// Tests using it must not call t.Parallel, because the default logger is global.
func captureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	previous := slog.Default()
	buffer := &bytes.Buffer{}
	slog.SetDefault(slog.New(slog.NewJSONHandler(buffer, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return buffer
}

// errorRecords decodes exactly the ERROR records emitted during a captured call.
func errorRecords(t *testing.T, buffer *bytes.Buffer) []map[string]any {
	t.Helper()
	records := []map[string]any{}
	text := strings.TrimSpace(buffer.String())
	if text == "" {
		return records
	}
	for _, line := range strings.Split(text, "\n") {
		var record map[string]any
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatalf("captured log line is not JSON: %v %q", err, line)
		}
		if record["level"] == "ERROR" {
			records = append(records, record)
		}
	}
	return records
}
func TestExecutionReadsCurrentInputAndOnlyReturnsOutputInMemory(t *testing.T) {
	for _, scope := range []string{"page", "project"} {
		f := newExecutionFixture(t)
		f.task.Scope = scope
		f.sources[0].Raw = "current saved original"
		f.sources[0].Translation = &editing.Translation{ID: 70, Content: "saved draft"}
		f.sources = append(f.sources, editing.Source{ID: 7, Raw: " \n　", Requirement: "required", Translation: &editing.Translation{ID: 71, Content: "existing translation without original"}})
		ctx := context.WithValue(context.Background(), f.key, "request value")
		calls := 0
		s, _ := NewService(f, nil, nil, translationModel(func(_ context.Context, input TranslationInput) (ModelResult, ModelMetadata, error) {
			calls++
			if len(input.Sources) != 1 || input.Sources[0].Content != "current saved original" {
				t.Fatal("execution did not read current saved business data", input)
			}
			return ModelResult{Items: []Item{{ItemKey: "line", SourceID: new(int64(6)), Translation: "proposal"}}}, ModelMetadata{}, nil
		}))
		task, err := s.ExecutePrefill(ctx, 30)
		if err != nil || task.Status != "succeeded" || task.Result == nil || task.Input.PageID != 1 || f.finishes != 1 || f.writes != 0 || f.task.Result != nil || len(f.task.Input.Sources) != 0 {
			t.Fatal("execution was coupled to saving or retained its input/output", task, err)
		}
		if len(task.Input.Sources) != 1 || task.Input.Sources[0].Current == nil || task.Input.Sources[0].Current.Content != "saved draft" {
			t.Fatal("execution did not capture the line's mounted current translation", task.Input.Sources)
		}
		repeated, err := s.ExecutePrefill(ctx, 30)
		if err != nil || calls != 1 || repeated.Result != nil {
			t.Fatal("terminal receipt was paid twice or replayed a persisted result", repeated, calls, err)
		}
	}
}
func TestExecutionCancellationAndStructuralChangesFenceLateOutput(t *testing.T) {
	for _, change := range []string{"cancel", "new generation", "structure", "image"} {
		f := newExecutionFixture(t)
		ctx := context.WithValue(context.Background(), f.key, "request value")
		s, _ := NewService(f, nil, nil, translationModel(func(context.Context, TranslationInput) (ModelResult, ModelMetadata, error) {
			if change == "cancel" {
				f.task.Status = "cancelled"
			} else if change == "new generation" {
				f.task.QueuedAt = f.task.QueuedAt.Add(time.Millisecond)
			} else if change == "image" {
				f.page.Page.AssetID = new(int64(88))
			} else {
				f.page.ProjectArchived = true
			}
			return ModelResult{Items: []Item{{ItemKey: "line", SourceID: new(int64(6)), Translation: "late proposal"}}}, ModelMetadata{}, nil
		}))
		task, err := s.ExecutePrefill(ctx, 30)
		if change == "cancel" {
			if err != nil || task.Status != "cancelled" || task.Result != nil {
				t.Fatal(task, err)
			}
		} else if change == "new generation" {
			if err != nil || task.Status != "running" || task.Result != nil || f.failCount != 0 || !task.QueuedAt.Equal(f.task.QueuedAt) {
				t.Fatal("an old execution changed or answered for the new task", task, f.task, err)
			}
		} else {
			var failure *biz.Error
			if !errors.As(err, &failure) || failure.Code != biz.CodeConflict || f.task.Status != "failed" {
				t.Fatal(f.task, err)
			}
		}
		if f.finishes != 0 || f.writes != 0 || f.task.Result != nil {
			t.Fatal("late output mutated a page or terminal receipt")
		}
	}
}
func TestExecutionFailureLogsOnceWhenTheReceiptTransitions(t *testing.T) {
	f := newExecutionFixture(t)
	cause := errors.New("provider failed")
	ctx := context.WithValue(context.Background(), f.key, "request value")
	logs := captureLogs(t)
	s, _ := NewService(f, nil, nil, translationModel(func(context.Context, TranslationInput) (ModelResult, ModelMetadata, error) {
		return ModelResult{}, ModelMetadata{}, cause
	}))
	if _, err := s.ExecutePrefill(ctx, 30); !errors.Is(err, cause) || f.failCount != 1 || f.task.Status != "failed" {
		t.Fatal("failed receipt was not recorded once", f.task, err)
	}
	records := errorRecords(t, logs)
	if len(records) != 1 {
		t.Fatalf("recorded failure emitted %d error log records, want exactly 1", len(records))
	}
	record := records[0]
	if record["msg"] != "Prefill execution failed" || record["task_id"] != float64(f.task.ID) ||
		record["task_kind"] != "prefill" || record["phase_code"] != "model_failed" ||
		record["error"] != cause.Error() {
		t.Fatal("failure log lost its canonical diagnosis", record)
	}
}
func TestExecutionLateFailureOnTerminalReceiptIsNotLogged(t *testing.T) {
	for _, terminal := range []string{"cancelled", "succeeded"} {
		t.Run(terminal, func(t *testing.T) {
			f := newExecutionFixture(t)
			cause := errors.New("late provider failure")
			ctx := context.WithValue(context.Background(), f.key, "request value")
			logs := captureLogs(t)
			s, _ := NewService(f, nil, nil, translationModel(func(context.Context, TranslationInput) (ModelResult, ModelMetadata, error) {
				f.task.Status = terminal
				return ModelResult{}, ModelMetadata{}, cause
			}))
			if _, err := s.ExecutePrefill(ctx, 30); !errors.Is(err, cause) || f.failCount != 1 || f.task.Status != terminal {
				t.Fatal("late failure changed the terminal receipt", f.task, err)
			}
			if records := errorRecords(t, logs); len(records) != 0 {
				t.Fatal("late failure on a terminal receipt was logged as a failure", records)
			}
		})
	}
}

func TestExecutionLateFailureCannotCloseReplacementGeneration(t *testing.T) {
	f := newExecutionFixture(t)
	ctx := context.WithValue(context.Background(), f.key, "request value")
	logs := captureLogs(t)
	service, _ := NewService(f, nil, nil, translationModel(func(context.Context, TranslationInput) (ModelResult, ModelMetadata, error) {
		f.task.QueuedAt = f.task.QueuedAt.Add(time.Millisecond)
		return ModelResult{}, ModelMetadata{}, errors.New("old provider failure")
	}))
	current, err := service.ExecutePrefill(ctx, f.task.ID)
	if err != nil || current.Status != "running" || !current.QueuedAt.Equal(f.task.QueuedAt) || current.Result != nil || f.finishes != 0 || len(errorRecords(t, logs)) != 0 {
		t.Fatal("shared failure path changed the replacement or escalated an obsolete delivery", current, f.task, err)
	}
}
func TestExecutionFailureReceiptSurvivesRequestCancellationAndPreservesBothCauses(t *testing.T) {
	f := newExecutionFixture(t)
	cause, receipt := errors.New("provider failed"), errors.New("receipt failed")
	f.failureErr = receipt
	ctx, cancel := context.WithCancel(context.WithValue(context.Background(), f.key, "request value"))
	logs := captureLogs(t)
	s, _ := NewService(f, nil, nil, translationModel(func(context.Context, TranslationInput) (ModelResult, ModelMetadata, error) {
		cancel()
		return ModelResult{}, ModelMetadata{}, cause
	}))
	_, err := s.ExecutePrefill(ctx, 30)
	if !errors.Is(err, cause) || !errors.Is(err, receipt) || f.failCount != 1 || f.task.Status != "failed" || f.task.Result != nil {
		t.Fatal("lost failure record or original cause", f.task, err)
	}
	records := errorRecords(t, logs)
	if len(records) != 1 || records[0]["msg"] != "Prefill failure could not be recorded" ||
		records[0]["task_kind"] != "prefill" || records[0]["phase_code"] != "model_failed" ||
		records[0]["error"] != cause.Error() || records[0]["record_error"] != receipt.Error() {
		t.Fatal("record write failure lost the original cause or the storage error", records)
	}
}
func TestCompletionFailureDoesNotImplicitlyCallModelAgain(t *testing.T) {
	f := newExecutionFixture(t)
	f.completeErr = errors.New("completion failed")
	ctx := context.WithValue(context.Background(), f.key, "request value")
	calls := 0
	s, _ := NewService(f, nil, nil, translationModel(func(context.Context, TranslationInput) (ModelResult, ModelMetadata, error) {
		calls++
		return ModelResult{Items: []Item{{ItemKey: "line", SourceID: new(int64(6)), Translation: "proposal"}}}, ModelMetadata{}, nil
	}))
	_, err := s.ExecutePrefill(ctx, 30)
	if !errors.Is(err, f.completeErr) || f.task.Status != "failed" || f.task.Result != nil || calls != 1 {
		t.Fatal(f.task, calls, err)
	}
	_, err = s.ExecutePrefill(ctx, 30)
	if err != nil || calls != 1 {
		t.Fatal("a failed task reran without a new retry object", calls, err)
	}
}

type resultWriterFixture func(context.Context, PrefillTask) error

func (f resultWriterFixture) Store(ctx context.Context, task PrefillTask) error { return f(ctx, task) }
func TestResultDeliveryFailureRollsBackSuccessWithoutSavingOrRerunning(t *testing.T) {
	f := newExecutionFixture(t)
	ctx := context.WithValue(context.Background(), f.key, "request value")
	calls, stores := 0, 0
	cause := errors.New("Redis unavailable")
	service, _ := NewService(f, nil, nil, translationModel(func(context.Context, TranslationInput) (ModelResult, ModelMetadata, error) {
		calls++
		return ModelResult{Items: []Item{{ItemKey: "line", SourceID: new(int64(6)), Translation: "proposal"}}}, ModelMetadata{}, nil
	}), ResultStores{Prefill: resultWriterFixture(func(_ context.Context, value PrefillTask) error {
		stores++
		if value.Status != "succeeded" || value.Result == nil {
			t.Fatal("missing completed result", value)
		}
		return cause
	})})
	if _, err := service.ExecutePrefill(ctx, 30); !errors.Is(err, cause) {
		t.Fatal(err)
	}
	if f.task.Status != "failed" || f.finishes != 0 || f.writes != 0 || stores != 1 || calls != 1 {
		t.Fatal(f.task, f.finishes, f.writes, stores, calls)
	}
	if _, err := service.ExecutePrefill(ctx, 30); err != nil || calls != 1 {
		t.Fatal("paid inference rerun", err, calls)
	}
}

type translationModel func(context.Context, TranslationInput) (ModelResult, ModelMetadata, error)

func (f translationModel) GenerateTranslations(ctx context.Context, in TranslationInput) (ModelResult, ModelMetadata, error) {
	return f(ctx, in)
}

type workflowFixture struct {
	Repository
	Writer
	page          editing.PageState
	sources       []editing.Source
	task          PrefillTask
	analysis      AnalysisTask
	claimed       PrefillTask
	claimedCall   AnalysisTask
	locked        bool
	events        []string
	input         Input
	writes        int
	finishes      int
	stages        int
	lockTaskCalls int
	finishOnCheck bool
	taskJobs      int
	taskBatchJobs int
	groups        []tasks.Admission
	groupError    error
	createdTasks  []PrefillTask
}

func (f *workflowFixture) Admit(_ context.Context, admission tasks.Admission) (int64, []tasks.Metadata, error) {
	if f.groupError != nil {
		return 0, nil, f.groupError
	}
	f.groups = append(f.groups, admission)
	receipts := make([]tasks.Metadata, 0, len(admission.Drafts))
	for _, draft := range admission.Drafts {
		metadata := tasks.Base{ID: max(int64(29), f.task.ID) + int64(len(f.createdTasks)+1),
			Kind: admission.Kind, ProjectID: draft.ProjectID, InitiatedBy: admission.ActorID, RetryCount: admission.RetryCount, Status: "queued"}
		f.input = Input{PageID: draft.PageID}
		f.createdTasks = append(f.createdTasks, PrefillTask{Base: metadata, PageID: draft.PageID})
		f.analysis = AnalysisTask{Base: metadata, PageID: draft.PageID, Mode: "text", Scope: admission.Scope}
		receipts = append(receipts, metadata)
	}
	return 1, receipts, nil
}

func (f *workflowFixture) Within(ctx context.Context, run func(Writer) error) error {
	return run(f)
}
func (f *workflowFixture) LockProject(context.Context, int64) (bool, error) {
	return f.page.ProjectArchived, nil
}
func (f *workflowFixture) LanguagePair(context.Context, int64) (LanguagePair, error) {
	return LanguagePair{ProjectID: 2, Source: "ja", Target: "zh-CN"}, nil
}
func (f *workflowFixture) SourceLanguage(context.Context, int64) (string, error) {
	return "ja", nil
}

func (f *workflowFixture) Pages(_ context.Context, _ int64, scope *int64) ([]editing.Page, error) {
	if f.page.Page.ID == 0 || scope != nil && *scope != f.page.Page.ID {
		return nil, nil
	}
	return []editing.Page{f.page.Page}, nil
}
func (f *workflowFixture) LockPage(context.Context, int64) (editing.PageState, error) {
	f.events = append(f.events, "lock")
	f.locked = true
	return f.page, nil
}
func (f *workflowFixture) LiveSources(context.Context, int64) ([]editing.Source, error) {
	f.events = append(f.events, "sources")
	if !f.locked {
		return nil, errors.New("sources must be read after their page lock")
	}
	return f.sources, nil
}
func (f *workflowFixture) CaptureContext(context.Context, int64, int64) (TranslationContext, []TermReference, error) {
	return TranslationContext{}, nil, nil
}
func (f *workflowFixture) EnqueueTask(context.Context, int64) error {
	f.taskJobs++
	return nil
}
func (f *workflowFixture) EnqueueTaskBatch(context.Context, []int64) error {
	f.taskBatchJobs++
	return nil
}
func (f *workflowFixture) Notify(context.Context, int64, int64, string) error { return nil }
func (f *workflowFixture) ClaimTask(context.Context, int64) (PrefillTask, bool, error) {
	return f.claimed, true, nil
}
func (f *workflowFixture) ClaimAnalysis(context.Context, int64) (AnalysisTask, bool, error) {
	return f.claimedCall, true, nil
}
func (f *workflowFixture) LockTask(context.Context, int64) (PrefillTask, error) {
	f.lockTaskCalls++
	if f.finishOnCheck && f.lockTaskCalls == 2 {
		f.task.Status = "succeeded"
	}
	return f.task, nil
}
func (f *workflowFixture) LockAnalysis(context.Context, int64) (AnalysisTask, error) {
	return f.analysis, nil
}
func (f *workflowFixture) CompleteTask(_ context.Context, task PrefillTask) (PrefillTask, error) {
	f.finishes++
	f.task = task
	f.task.Status = "succeeded"
	f.task.Input, f.task.Result = Input{}, nil
	return f.task, nil
}
func (f *workflowFixture) CompleteAnalysis(_ context.Context, task AnalysisTask) (AnalysisTask, error) {
	f.finishes++
	f.analysis = task
	f.analysis.Status = "succeeded"
	// The terminal receipt stores no model exchange; only the caller keeps the transient result.
	f.analysis.Result = nil
	f.analysis.Snapshot = AnalysisSnapshot{}
	return f.analysis, nil
}
func (f *workflowFixture) Task(context.Context, int64) (PrefillTask, error) { return f.task, nil }
func (f *workflowFixture) Analysis(context.Context, int64) (AnalysisTask, error) {
	return f.analysis, nil
}
func (f *workflowFixture) CancelTask(_ context.Context, task PrefillTask) (PrefillTask, error) {
	task.Status = "cancelled"
	return task, nil
}
func (f *workflowFixture) CancelAnalysis(_ context.Context, task AnalysisTask) (AnalysisTask, error) {
	task.Status = "cancelled"
	return task, nil
}
func admittedPage() editing.PageState {
	return editing.PageState{Page: editing.Page{ID: 1, ProjectID: 2, Kind: "text"}}
}

func TestPrefillAdmissionChecksSourcesOnlyAfterWritablePageLock(t *testing.T) {
	for _, row := range []struct {
		name   string
		change func(*editing.PageState)
	}{
		{"current", func(*editing.PageState) {}},
		{"archived project", func(p *editing.PageState) { p.ProjectArchived = true }},
		{"archived empty project", func(p *editing.PageState) { p.ProjectArchived, p.Page.ID = true, 0 }},
	} {
		t.Run(row.name, func(t *testing.T) {
			fixture := &workflowFixture{page: admittedPage(), sources: []editing.Source{{ID: 6, Raw: "locked original", Requirement: "required"}}}
			row.change(&fixture.page)
			service, err := NewService(fixture, nil, nil, translationModel(func(context.Context, TranslationInput) (ModelResult, ModelMetadata, error) {
				t.Fatal("admission called the model")
				return ModelResult{}, ModelMetadata{}, nil
			}))
			if err != nil {
				t.Fatal(err)
			}
			ids, err := service.Start(context.Background(), Admission{Actor: biz.Actor{ID: 9}, CanEditTranslation: true}, 2, StartInput{})
			if row.name != "current" {
				var failure *biz.Error
				if !errors.As(err, &failure) || failure.Code != biz.CodeConflict || len(fixture.events) != 0 {
					t.Fatalf("unwritable page was admitted: %v, %v", err, fixture.events)
				}
				return
			}
			if err != nil || len(ids) != 1 || !reflect.DeepEqual(fixture.events, []string{"lock", "sources"}) || fixture.input.PageID != 1 || len(fixture.input.Sources) != 0 || fixture.input.Context != nil {
				t.Fatalf("admission must check the locked page without storing execution input: %+v, %v, events=%v", fixture.input, err, fixture.events)
			}
		})
	}
}

func TestPrefillAdmissionSelectsSavedOriginalsWithoutDiscoveringImages(t *testing.T) {
	for _, scope := range []*int64{nil, new(int64(1))} {
		for _, row := range []struct {
			name    string
			sources []editing.Source
			want    bool
		}{
			{name: "no originals"},
			{name: "blank originals", sources: []editing.Source{{ID: 11, Raw: " \t\n", Requirement: "required"}}},
			{name: "separator originals", sources: []editing.Source{{ID: 11, Raw: "  \n", Requirement: "separator"}}},
			{name: "saved original", sources: []editing.Source{{ID: 11, Raw: "original", Requirement: "required"}}, want: true},
		} {
			t.Run(row.name, func(t *testing.T) {
				f := &workflowFixture{page: admittedPage(), sources: row.sources}
				f.page.Page.Kind, f.page.Page.AssetID = "image", new(int64(7))
				s, _ := NewService(f, nil, nil, translationModel(func(context.Context, TranslationInput) (ModelResult, ModelMetadata, error) {
					t.Fatal("admission called inference")
					return ModelResult{}, ModelMetadata{}, nil
				}))
				ids, err := s.Start(context.Background(), Admission{Actor: biz.Actor{ID: 9}, CanEditSource: true, CanEditTranslation: true}, 2, StartInput{ScopePageID: scope})
				if err != nil || (len(ids) == 1) != row.want {
					t.Fatal("unexpected prefill admission", ids, err)
				}
				wantBatch := 0
				if row.want {
					wantBatch = 1
				}
				if f.taskJobs != 0 || f.taskBatchJobs != wantBatch || len(f.input.Sources) != 0 {
					t.Fatal("wrong queue or persisted model input", f.taskJobs, f.taskBatchJobs, f.input)
				}
			})
		}
	}
}

func TestPrefillEverySubmissionCreatesNewTasksWithoutIdempotencyLookup(t *testing.T) {
	f := &workflowFixture{page: admittedPage(), sources: []editing.Source{{ID: 6, Raw: "original", Requirement: "required"}}}
	s, _ := NewService(f, nil, nil, translationModel(func(context.Context, TranslationInput) (ModelResult, ModelMetadata, error) {
		return ModelResult{}, ModelMetadata{}, nil
	}))
	admission := Admission{Actor: biz.Actor{ID: 9}, CanEditTranslation: true}
	first, err := s.Start(context.Background(), admission, 2, StartInput{})
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.Start(context.Background(), admission, 2, StartInput{})
	if err != nil || reflect.DeepEqual(first, second) || len(f.groups) != 2 {
		t.Fatal("submission was reused", first, second, f.groups, err)
	}
}

func TestPrefillRetryCreatesIndependentTaskAndPreservesGroupScope(t *testing.T) {
	for _, scope := range []string{"page", "project"} {
		f := &workflowFixture{page: admittedPage(), task: PrefillTask{Base: tasks.Base{ID: 30, ProjectID: 2, InitiatedBy: 9, Status: "failed", RetryCount: 2},
			PageID: 1,
			Scope:  scope}}
		original := f.task
		s, _ := NewService(f, nil, nil, nil)
		ids, groupID, err := s.RetryPrefillBatch(context.Background(), biz.Actor{ID: 9}, []int64{30}, tasks.Admission{})
		if err != nil || !reflect.DeepEqual(ids, []int64{31}) || groupID != 1 || !reflect.DeepEqual(f.task, original) || len(f.groups) != 1 || f.groups[0].Scope != scope {
			t.Fatal("retry did not preserve the prior task or create a fresh group", ids, groupID, f.task, f.groups, err)
		}
		created := f.createdTasks[0]
		if created.RetryCount != 3 || created.InitiatedBy != 9 || created.Status != tasks.StatusQueued ||
			created.Input.PageID != 0 || created.Result != nil || created.StartedAt != nil || created.FinishedAt != nil || f.groups[0].RetryCount != created.RetryCount {
			t.Fatal("business retry admission inherited execution data or lost its retry count", created, f.groups[0])
		}
		wantJobs := 1
		if f.taskBatchJobs != wantJobs {
			t.Fatal("retry used result retention to choose its execution path", f.taskBatchJobs)
		}
	}
}
