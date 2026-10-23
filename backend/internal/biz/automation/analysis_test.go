package automation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"
	"testing"
	"time"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/delivery"
	"poncis/backend/internal/biz/editing"
	"poncis/backend/internal/biz/tasks"
)

type analysisModel func(context.Context, PageAnalysisInput) (ModelResult, ModelMetadata, error)

func (f analysisModel) AnalyzePage(ctx context.Context, in PageAnalysisInput) (ModelResult, ModelMetadata, error) {
	return f(ctx, in)
}

type analysisExecutionFixture struct {
	*workflowFixture
	failed int
}

func (f *analysisExecutionFixture) Within(ctx context.Context, run func(Writer) error) error {
	return run(f)
}
func (f *analysisExecutionFixture) Asset(context.Context, int64) (delivery.Asset, error) {
	return delivery.Asset{Status: "ready", AccessState: "open", ContentType: new("image/png")}, nil
}
func (f *analysisExecutionFixture) Open(context.Context, delivery.ObjectRef) (io.ReadCloser, error) {
	return io.NopCloser(strings.NewReader("image")), nil
}
func (f *analysisExecutionFixture) FailAnalysis(_ context.Context, expected tasks.Metadata) (bool, error) {
	if f.analysis.Status != "running" || !f.analysis.Metadata().SameIdentity(expected) {
		return false, nil
	}
	f.failed++
	f.analysis.Status = "failed"
	return true, nil
}
func analysisExecutionPage() editing.PageState {
	state := admittedPage()
	state.Page.Kind, state.Page.AssetID = "image", new(int64(7))
	return state
}

func TestOriginalExtractionExecutionCapturesAllSavedEntriesAndReturnsOnlyTransientResult(t *testing.T) {
	for _, empty := range []bool{false, true} {
		t.Run(map[bool]string{false: "existing plus new", true: "empty page"}[empty], func(t *testing.T) {
			call := AnalysisTask{Base: tasks.Base{ID: 31, ProjectID: 2, InitiatedBy: 9, Status: "running", QueuedAt: time.UnixMilli(1)},
				PageID: 1,
				Mode:   "both"}
			f := &analysisExecutionFixture{workflowFixture: &workflowFixture{page: analysisExecutionPage(), analysis: call, claimedCall: call}}
			if !empty {
				f.sources = []editing.Source{{ID: 7, Raw: "saved", Order: 1, Requirement: "required", X: new(0.2), Y: new(0.3), PositionType: new("inside")}, {ID: 8, Raw: "", Order: 2, Requirement: "separator"}}
			}
			model := analysisModel(func(_ context.Context, in PageAnalysisInput) (ModelResult, ModelMetadata, error) {
				if in.Mode != "text" || string(in.Image) != "image" || in.ContentType != "image/png" || in.SourceLanguage != "ja" || in.InitialPage != empty || !reflect.DeepEqual(in.Sources, providerSources(f.sources)) {
					t.Fatal("model did not receive complete current page", in)
				}
				items := []Item{}
				if !empty {
					items = []Item{analysisItem("saved", 1, new(int64(7)), "订正后的原文更完整"), analysisItem("new", 2, nil, "新原文"), analysisItem("completed", 3, new(int64(8)), "新たに読めた原文")}
				}
				return ModelResult{Items: items}, ModelMetadata{}, nil
			})
			s, _ := NewService(f, f, model, nil)
			value, err := s.ExecuteAnalysis(context.Background(), 31)
			if value.Result != nil && len(value.Result.Items) == 1 && value.Result.Items[0].Content != nil {
			}
			if err != nil || value.Status != "succeeded" || value.Mode != "text" || value.Result == nil || f.analysis.Result != nil || len(f.analysis.Snapshot.Sources) != 0 || f.failed != 0 || f.writes != 0 || f.finishes != 1 {
				t.Fatal("recognition wrote business content or lost transient output", value, f, err)
			}
			if !empty && (len(value.Result.Items) != 3 || value.Result.Items[0].ItemKey != "existing:7" || value.Result.Items[1].SourceID != nil || value.Result.Items[2].SourceID == nil || *value.Result.Items[2].SourceID != 8 || deref(value.Result.Items[0].Content) != "订正后的原文更完整" || f.sources[0].Raw != "saved") {
				t.Fatal("missing or unordered complete page", value.Result)
			}
		})
	}
}

func TestOriginalExtractionUsesCanonicalMarkerCoordinates(t *testing.T) {
	call := AnalysisTask{Base: tasks.Base{ID: 31, ProjectID: 2, InitiatedBy: 9, Status: "running", QueuedAt: time.UnixMilli(1)},
		PageID: 1,
		Mode:   "text"}
	x, y := 0.251234567, 0.401234567
	f := &analysisExecutionFixture{workflowFixture: &workflowFixture{page: analysisExecutionPage(), analysis: call, claimedCall: call,
		sources: []editing.Source{{ID: 7, Raw: "saved", Order: 1, X: &x, Y: &y, PositionType: new("inside")}}}}
	model := analysisModel(func(_ context.Context, in PageAnalysisInput) (ModelResult, ModelMetadata, error) {
		if len(in.Sources) != 1 || *in.Sources[0].X != 0.2512 || *in.Sources[0].Y != 0.4012 {
			t.Fatal("model input did not use the shared marker precision", in.Sources)
		}
		existing := analysisItem("saved", 1, new(int64(7)), "recognized original")
		existing.X, existing.Y = new(x), new(y)
		discovered := analysisItem("new", 2, nil, "new original")
		discovered.X, discovered.Y = new(0.7123456), new(0.8234567)
		return ModelResult{Items: []Item{existing, discovered}}, ModelMetadata{}, nil
	})
	s, _ := NewService(f, f, model, nil)
	value, err := s.ExecuteAnalysis(context.Background(), call.ID)
	if err != nil || value.Status != "succeeded" || value.Result == nil || len(value.Snapshot.Sources) != 1 || len(value.Result.Items) != 2 {
		t.Fatal("canonical recognition result was not delivered", value, err)
	}
	if *value.Snapshot.Sources[0].X != 0.2512 || *value.Snapshot.Sources[0].Y != 0.4012 ||
		*value.Result.Items[0].X != 0.2512 || *value.Result.Items[0].Y != 0.4012 ||
		*value.Result.Items[1].X != 0.7123 || *value.Result.Items[1].Y != 0.8235 {
		t.Fatal("snapshot and returned positions do not share coordinate precision", value.Snapshot, value.Result)
	}
	if *f.sources[0].X != 0.251234567 || *f.sources[0].Y != 0.401234567 || x != 0.251234567 || y != 0.401234567 {
		t.Fatal("capturing or recognizing a page mutated repository input", f.sources)
	}
}

func TestOriginalExtractionRepairsInvalidCompletionAndDropsCancelledLateOutput(t *testing.T) {
	for _, phase := range []string{"cancelled before capture", "cancelled during model", "new generation", "incomplete output", "image replaced", "existing position moved", "existing relative order changed"} {
		t.Run(phase, func(t *testing.T) {
			call := AnalysisTask{Base: tasks.Base{ID: 31, ProjectID: 2, InitiatedBy: 9, Status: "running", QueuedAt: time.UnixMilli(1)},
				PageID: 1,
				Mode:   "text"}
			f := &analysisExecutionFixture{workflowFixture: &workflowFixture{page: analysisExecutionPage(), analysis: call, claimedCall: call, sources: []editing.Source{{ID: 7, Raw: "saved", X: new(0.2), Y: new(0.3), PositionType: new("inside")}}}}
			if phase == "cancelled before capture" {
				f.analysis.Status = "cancelled"
			}
			if phase == "existing relative order changed" {
				f.sources = append(f.sources, editing.Source{ID: 8, Raw: "第二条原文"})
			}
			model := analysisModel(func(context.Context, PageAnalysisInput) (ModelResult, ModelMetadata, error) {
				if phase == "cancelled before capture" {
					t.Fatal("cancelled work reached model")
				}
				if phase == "cancelled during model" {
					f.analysis.Status = "cancelled"
				}
				if phase == "new generation" {
					f.analysis.QueuedAt = f.analysis.QueuedAt.Add(time.Millisecond)
				}
				if phase == "image replaced" {
					f.page.Page.AssetID = new(int64(8))
				}
				items := []Item{analysisItem("saved", 1, new(int64(7)), "原文")}
				if phase == "incomplete output" {
					items = nil
				}
				if phase == "existing position moved" {
					items[0].X = new(0.4)
				}
				if phase == "existing relative order changed" {
					items[0].Order = new(int64(2))
					items = append(items, analysisItem("second", 1, new(int64(8)), "第二条原文"))
				}
				return ModelResult{Items: items}, ModelMetadata{}, nil
			})
			s, _ := NewService(f, f, model, nil)
			value, err := s.ExecuteAnalysis(context.Background(), 31)
			if value.Result != nil && len(value.Result.Items) == 1 && value.Result.Items[0].Content != nil {
			}
			cancelled := strings.HasPrefix(phase, "cancelled")
			ignored := cancelled || phase == "new generation"
			repaired := phase == "existing position moved" || phase == "existing relative order changed"
			if repaired {
				if err != nil || value.Status != "succeeded" || value.Result == nil || f.failed != 0 {
					t.Fatal("recoverable model deviation was not repaired", value, f.failed, err)
				}
				return
			}
			if (err == nil) != ignored || value.Result != nil || f.finishes != 0 || f.writes != 0 || (f.failed == 0) != ignored {
				t.Fatal("invalid or cancelled result was delivered", value, f.failed, f.finishes, err)
			}
			if cancelled && value.Status != "cancelled" {
				t.Fatal("cancelled receipt changed", value)
			}
			if phase == "new generation" && (value.Status != "running" || !value.QueuedAt.Equal(f.analysis.QueuedAt)) {
				t.Fatal("an old execution changed or answered for the new task", value, f.analysis)
			}
		})
	}
}

func TestOriginalExtractionAdmissionRejectsRemovedModesAndNormalizesDefault(t *testing.T) {
	for _, mode := range []string{"", "text", "markers", "both", "other"} {
		f := &independentAnalysisFixture{workflowFixture: &workflowFixture{page: analysisExecutionPage()}}
		s, _ := NewService(f, f, f, nil)
		call, err := s.Analyze(context.Background(), Admission{Actor: biz.Actor{ID: 9}, CanEditSource: true}, 1, AnalyzeArguments{PageID: 1, Mode: mode})
		if mode == "" || mode == "text" {
			if err != nil || call.Mode != "text" || len(f.groups) != 1 {
				t.Fatal("default was not normalized", call, f.groups, err)
			}
		} else if err == nil || len(f.groups) != 0 || f.taskJobs != 0 {
			t.Fatal("removed mode was admitted", mode, call, err)
		}
	}
}

func TestOriginalExtractionCompletionLogsSafeCoverageCounts(t *testing.T) {
	logs := captureLogs(t)
	call := AnalysisTask{Base: tasks.Base{ID: 31, ProjectID: 2, InitiatedBy: 9, Status: "running", QueuedAt: time.UnixMilli(1)},
		PageID: 1,
		Mode:   "text"}
	const original = "private original sentinel"
	const newText = "private newly detected sentinel"
	f := &analysisExecutionFixture{workflowFixture: &workflowFixture{page: analysisExecutionPage(), analysis: call, claimedCall: call, sources: []editing.Source{{ID: 7, Raw: original, Order: 1}, {ID: 8, Raw: "", Order: 2}}}}
	model := analysisModel(func(context.Context, PageAnalysisInput) (ModelResult, ModelMetadata, error) {
		return ModelResult{Items: []Item{analysisItem("saved", 1, new(int64(7)), original), analysisItem("completed", 2, new(int64(8)), "newly read original"), analysisItem("new", 3, nil, newText)}}, ModelMetadata{Model: "isolated-model", PromptVersion: "source-extraction-v10", RequestID: "isolated-request"}, nil
	})
	s, _ := NewService(f, f, model, nil)
	result, err := s.ExecuteAnalysis(context.Background(), 31)
	if err != nil || result.Status != "succeeded" {
		t.Fatal(result, err)
	}
	var entry map[string]any
	if err = json.Unmarshal(logs.Bytes(), &entry); err != nil {
		t.Fatal("completion log is not structured", logs.String(), err)
	}
	if entry["msg"] != "analysis completed" || entry["captured_count"] != float64(2) || entry["items"] != float64(3) || entry["new_count"] != float64(1) || entry["unread_count"] != float64(0) || entry["prompt_version"] != "source-extraction-v10" || entry["image_bytes"] != float64(5) {
		t.Fatal("coverage statistics missing", entry)
	}
	if strings.Contains(logs.String(), original) || strings.Contains(logs.String(), newText) {
		t.Fatal("original text leaked into completion statistics")
	}
}

func TestOriginalExtractionRejectsBlankCapturedTextWithoutInventingContent(t *testing.T) {
	for _, blank := range []string{"", " \n\t　"} {
		t.Run(map[bool]string{true: "empty", false: "unicode whitespace"}[blank == ""], func(t *testing.T) {
			logs := captureLogs(t)
			call := AnalysisTask{Base: tasks.Base{ID: 31, ProjectID: 2, InitiatedBy: 9, Status: "running", QueuedAt: time.UnixMilli(1)},
				PageID: 1,
				Mode:   "text"}
			f := &analysisExecutionFixture{workflowFixture: &workflowFixture{page: analysisExecutionPage(), analysis: call, claimedCall: call, sources: []editing.Source{{ID: 7, Order: 1, Raw: ""}}}}
			attempts := 0
			model := analysisModel(func(_ context.Context, input PageAnalysisInput) (ModelResult, ModelMetadata, error) {
				attempts++
				if attempts > 1 && (!strings.Contains(input.Correction, "original_text") || !strings.Contains(input.Correction, "source_id=7")) {
					t.Fatal("retry lacks precise correction", input.Correction)
				}
				return ModelResult{Items: []Item{analysisItem("still blank", 1, new(int64(7)), blank)}}, ModelMetadata{Model: "test-model", PromptVersion: "source-extraction-v19", RequestID: "provider-request"}, nil
			})
			s, _ := NewService(f, f, model, nil)
			value, err := s.ExecuteAnalysis(context.Background(), 31)
			if !errors.Is(err, ErrInvalidModelOutput) || value.Result != nil || f.analysis.Status != "failed" || f.failed != 1 || attempts != 3 {
				t.Fatal("unrecognized text was counted as completed", value, f.analysis, f.failed, attempts, err)
			}
			if strings.Contains(logs.String(), "analysis completed") || !strings.Contains(logs.String(), "\"attempt\":3") {
				t.Fatal("bounded failure was not recorded", logs.String())
			}
		})
	}
}

// This protects the user's single submission across mixed transport and content
// failures. The fixture proves the bounded execution contract, not OCR accuracy.
func TestOriginalExtractionCorrectsWithinOneSharedAttemptBudget(t *testing.T) {
	for _, tc := range []struct {
		name     string
		first    error
		expected int
		succeeds bool
	}{
		{"business then success", nil, 2, true},
		{"transient then business then success", &RetryableModelError{Cause: errors.New("temporary provider failure")}, 3, true},
		{"protocol then business then success", ErrInvalidModelOutput, 3, true},
		{"permanent provider failure", errors.New("provider unauthorized"), 1, false},
		{"context cancelled", context.Canceled, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logs := captureLogs(t)
			call := AnalysisTask{Base: tasks.Base{ID: 31, ProjectID: 2, InitiatedBy: 9, Status: "running", QueuedAt: time.UnixMilli(1)}, PageID: 1, Mode: "text"}
			f := &analysisExecutionFixture{workflowFixture: &workflowFixture{page: analysisExecutionPage(), analysis: call, claimedCall: call,
				sources: []editing.Source{{ID: 8, Order: 2, Raw: "", X: new(0.8), Y: new(0.9), PositionType: new("outside")}, {ID: 7, Order: 1, Raw: "private saved original", X: new(0.2), Y: new(0.3), PositionType: new("inside")}}}}
			attempts := 0
			model := analysisModel(func(_ context.Context, input PageAnalysisInput) (ModelResult, ModelMetadata, error) {
				attempts++
				if len(input.Sources) != 2 || input.Sources[0].ID != 7 || input.Sources[1].ID != 8 || input.Sources[1].Content != "" {
					t.Fatal("retry changed frozen sources", input.Sources)
				}
				if attempts == 1 && input.Correction != "" {
					t.Fatal("first attempt has stale feedback", input.Correction)
				}
				if attempts == 1 && tc.first != nil {
					return ModelResult{}, ModelMetadata{RequestID: "attempt-1"}, tc.first
				}
				businessAttempt := 1
				if tc.first != nil {
					businessAttempt++
				}
				if attempts == businessAttempt {
					return ModelResult{}, ModelMetadata{RequestID: "missing-sources"}, nil
				}
				if !strings.Contains(input.Correction, "source_references") || strings.Contains(input.Correction, "private saved original") {
					t.Fatal("correction lost safe failure detail", input.Correction)
				}
				return ModelResult{Items: []Item{analysisItem("8", 30, new(int64(8)), "補完"), analysisItem("new", 20, nil, "新しい"), analysisItem("7", 10, new(int64(7)), "認識")}}, ModelMetadata{RequestID: "corrected-response"}, nil
			})
			s, _ := NewService(f, f, model, nil)
			value, err := s.ExecuteAnalysis(context.Background(), call.ID)
			if attempts != tc.expected || (err == nil) != tc.succeeds || f.writes != 0 {
				t.Fatal("attempt budget or save boundary changed", attempts, value, err)
			}
			if !tc.succeeds {
				if f.failed != 1 || value.Result != nil {
					t.Fatal("failed call delivered output", value)
				}
				return
			}
			if value.Status != "succeeded" || value.Result == nil || len(value.Result.Items) != 3 || value.Result.Items[1].SourceID != nil || deref(value.Result.Items[2].Content) != "補完" || f.finishes != 1 {
				t.Fatal("corrected complete page was not delivered", value)
			}
			if strings.Contains(logs.String(), "private saved original") || !strings.Contains(logs.String(), "source_references") {
				t.Fatal("attempt telemetry lost safety or cause", logs.String())
			}
		})
	}
}

func TestOriginalExtractionStopsCorrectionAfterCancellation(t *testing.T) {
	call := AnalysisTask{Base: tasks.Base{ID: 31, ProjectID: 2, InitiatedBy: 9, Status: "running", QueuedAt: time.UnixMilli(1)}, PageID: 1}
	f := &analysisExecutionFixture{workflowFixture: &workflowFixture{page: analysisExecutionPage(), analysis: call, claimedCall: call, sources: []editing.Source{{ID: 7, Order: 1}}}}
	attempts := 0
	model := analysisModel(func(context.Context, PageAnalysisInput) (ModelResult, ModelMetadata, error) {
		attempts++
		f.analysis.Status = "cancelled"
		return ModelResult{}, ModelMetadata{}, nil
	})
	s, _ := NewService(f, f, model, nil)
	_, _ = s.ExecuteAnalysis(context.Background(), call.ID)
	if attempts != 1 || f.analysis.Status != "cancelled" || f.failed != 0 || f.finishes != 0 {
		t.Fatal("cancelled recognition retried", attempts, f)
	}
}

func TestOriginalExtractionBacksOffTemporaryFailuresWithinContext(t *testing.T) {
	for _, expires := range []bool{false, true} {
		t.Run(map[bool]string{false: "temporary outage", true: "deadline interrupts wait"}[expires], func(t *testing.T) {
			logs := captureLogs(t)
			call := AnalysisTask{Base: tasks.Base{ID: 31, ProjectID: 2, InitiatedBy: 9, Status: "running", QueuedAt: time.UnixMilli(1)}, PageID: 1}
			f := &analysisExecutionFixture{workflowFixture: &workflowFixture{page: analysisExecutionPage(), analysis: call, claimedCall: call}}
			ctx := context.Background()
			if expires {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, 25*time.Millisecond)
				defer cancel()
			}
			var called []time.Time
			model := analysisModel(func(context.Context, PageAnalysisInput) (ModelResult, ModelMetadata, error) {
				called = append(called, time.Now())
				return ModelResult{}, ModelMetadata{RequestID: "temporary-failure"}, &RetryableModelError{Cause: errors.New("model returned HTTP 429")}
			})
			s, _ := NewService(f, f, model, nil)
			_, err := s.ExecuteAnalysis(ctx, call.ID)
			wantCalls := 3
			if expires {
				wantCalls = 1
				if !errors.Is(err, context.DeadlineExceeded) {
					t.Fatal("deadline was lost", err)
				}
			}
			if err == nil || len(called) != wantCalls || f.finishes != 0 {
				t.Fatal("outage exhausted budget without waiting or escaped deadline", called, err)
			}
			if !expires && (called[1].Sub(called[0]) < 500*time.Millisecond || called[2].Sub(called[1]) < time.Second) {
				t.Fatal("temporary errors were retried immediately", called)
			}
			failures := errorRecords(t, logs)
			if len(failures) != 1 || failures[0]["attempts"] != float64(wantCalls) {
				t.Fatal("final failure lost attempt metadata", failures)
			}
		})
	}
}

func TestOriginalExtractionProtocolErrorsDoNotExposeResponseText(t *testing.T) {
	const private = "private original sentinel"
	for _, tc := range []struct {
		name     string
		cause    error
		category string
	}{
		{"unknown key", fmt.Errorf("%w: json: unknown field %q", ErrInvalidModelOutput, private), "unexpected JSON field"},
		{"wrong type", fmt.Errorf("%w: %w", ErrInvalidModelOutput, &json.UnmarshalTypeError{Value: private, Field: private}), "invalid JSON field type"},
		{"other protocol defect", fmt.Errorf("%w: %s", ErrInvalidModelOutput, private), "required output contract"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logs := captureLogs(t)
			call := AnalysisTask{Base: tasks.Base{ID: 31, ProjectID: 2, InitiatedBy: 9, Status: "running", QueuedAt: time.UnixMilli(1)}, PageID: 1}
			f := &analysisExecutionFixture{workflowFixture: &workflowFixture{page: analysisExecutionPage(), analysis: call, claimedCall: call}}
			attempts := 0
			model := analysisModel(func(_ context.Context, input PageAnalysisInput) (ModelResult, ModelMetadata, error) {
				attempts++
				if strings.Contains(input.Correction, private) || (attempts > 1 && input.Correction == "") {
					t.Fatal("unsafe or missing protocol feedback", input.Correction)
				}
				return ModelResult{}, ModelMetadata{}, tc.cause
			})
			s, _ := NewService(f, f, model, nil)
			_, err := s.ExecuteAnalysis(context.Background(), call.ID)
			if !errors.Is(err, ErrInvalidModelOutput) || attempts != 3 || strings.Contains(err.Error(), private) || strings.Contains(logs.String(), private) || !strings.Contains(logs.String(), tc.category) {
				t.Fatal("protocol diagnostics lost classification or exposed content", err, logs.String())
			}
		})
	}
}

func TestOriginalExtractionLateFailureCannotCloseReplacementGeneration(t *testing.T) {
	for _, cause := range []error{nil, ErrInvalidModelOutput, &RetryableModelError{Cause: errors.New("provider temporarily failed")}, errors.New("provider refused request")} {
		t.Run(fmt.Sprintf("%v", cause), func(t *testing.T) {
			logs := captureLogs(t)
			call := AnalysisTask{Base: tasks.Base{ID: 31, ProjectID: 2, InitiatedBy: 9, Status: "running", QueuedAt: time.UnixMilli(1)}, PageID: 1}
			f := &analysisExecutionFixture{workflowFixture: &workflowFixture{page: analysisExecutionPage(), analysis: call, claimedCall: call, sources: []editing.Source{{ID: 7, Order: 1}}}}
			attempts := 0
			model := analysisModel(func(context.Context, PageAnalysisInput) (ModelResult, ModelMetadata, error) {
				attempts++
				f.analysis.QueuedAt = call.QueuedAt.Add(time.Millisecond)
				// nil means a syntactically valid response with a missing saved source.
				return ModelResult{}, ModelMetadata{}, cause
			})
			s, _ := NewService(f, f, model, nil)
			current, err := s.ExecuteAnalysis(context.Background(), call.ID)
			if err != nil || attempts != 1 || f.analysis.Status != "running" || f.failed != 0 || f.finishes != 0 || current.Result != nil || !current.QueuedAt.Equal(f.analysis.QueuedAt) {
				t.Fatal("old failure changed or retried the replacement, or escaped to queue settlement", current, f.analysis, attempts, err)
			}
			if len(errorRecords(t, logs)) != 0 {
				t.Fatal("replacement was logged as failed", logs.String())
			}
		})
	}
}
