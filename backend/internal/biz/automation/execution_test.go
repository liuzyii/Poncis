package automation

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/editing"
	"poncis/backend/internal/biz/tasks"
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
func (f *executionFixture) FailTask(ctx context.Context, _ int64) (bool, error) {
	f.checkReceipt(ctx)
	f.failCount++
	if f.task.Status != "running" && f.task.Status != "queued" {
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
