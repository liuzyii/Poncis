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

type analysisModel func(context.Context, PageAnalysisInput) (PageRecognition, ModelMetadata, error)

func (f analysisModel) AnalyzePage(ctx context.Context, in PageAnalysisInput) (PageRecognition, ModelMetadata, error) {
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

func TestOriginalExtractionInitializesEmptyPageWithTransientResult(t *testing.T) {
	for _, hasText := range []bool{false, true} {
		t.Run(fmt.Sprint(hasText), func(t *testing.T) {
			call := AnalysisTask{Base: tasks.Base{ID: 31, ProjectID: 2, InitiatedBy: 9, Status: "running", QueuedAt: time.UnixMilli(1)},
				PageID: 1}
			f := &analysisExecutionFixture{workflowFixture: &workflowFixture{page: analysisExecutionPage(), analysis: call, claimedCall: call}}
			model := analysisModel(func(_ context.Context, in PageAnalysisInput) (PageRecognition, ModelMetadata, error) {
				if string(in.Image) != "image" || in.ContentType != "image/png" || in.SourceLanguage != "ja" {
					t.Fatal("model did not receive an empty current page", in)
				}
				answer := PageRecognition{}
				if hasText {
					answer.Items = []OriginalRecognition{recognitionOriginal("新原文")}
				}
				return answer, ModelMetadata{}, nil
			})
			service, _ := NewService(f, f, model, nil)
			value, err := service.ExecuteAnalysis(context.Background(), call.ID)
			if err != nil || value.Status != "succeeded" || value.Result == nil || f.analysis.Result != nil || f.failed != 0 || f.writes != 0 || f.finishes != 1 {
				t.Fatal("initialization wrote saved content or lost transient output", value, f, err)
			}
			if hasText && (len(value.Result.Items) != 1 || value.Result.Items[0].SourceID != nil || deref(value.Result.Items[0].Content) != "新原文") {
				t.Fatal("initialization did not return a new entry", value.Result)
			}
			if !hasText && len(value.Result.Items) != 0 {
				t.Fatal("blank image invented entries", value.Result)
			}
		})
	}
}

func TestOriginalExtractionUsesCanonicalMarkerCoordinates(t *testing.T) {
	call := AnalysisTask{Base: tasks.Base{ID: 31, ProjectID: 2, InitiatedBy: 9, Status: "running", QueuedAt: time.UnixMilli(1)}, PageID: 1}
	f := &analysisExecutionFixture{workflowFixture: &workflowFixture{page: analysisExecutionPage(), analysis: call, claimedCall: call}}
	model := analysisModel(func(_ context.Context, in PageAnalysisInput) (PageRecognition, ModelMetadata, error) {
		discovered := recognitionOriginal("new original")
		discovered.X, discovered.Y = new(0.7123456), new(0.8234567)
		return PageRecognition{Items: []OriginalRecognition{discovered}}, ModelMetadata{}, nil
	})
	service, _ := NewService(f, f, model, nil)
	value, err := service.ExecuteAnalysis(context.Background(), call.ID)
	if err != nil || value.Result == nil || len(value.Result.Items) != 1 || *value.Result.Items[0].X != 0.7123 || *value.Result.Items[0].Y != 0.8235 {
		t.Fatal("initialization lost canonical marker precision", value, err)
	}
}

func TestOriginalExtractionRejectsChangedSnapshotAndDropsCancelledLateOutput(t *testing.T) {
	for _, phase := range []string{"cancelled before capture", "cancelled during model", "new generation", "invalid output", "image replaced", "source inserted"} {
		t.Run(phase, func(t *testing.T) {
			call := AnalysisTask{Base: tasks.Base{ID: 31, ProjectID: 2, InitiatedBy: 9, Status: "running", QueuedAt: time.UnixMilli(1)}, PageID: 1}
			f := &analysisExecutionFixture{workflowFixture: &workflowFixture{page: analysisExecutionPage(), analysis: call, claimedCall: call}}
			if phase == "cancelled before capture" {
				f.analysis.Status = "cancelled"
			}
			model := analysisModel(func(context.Context, PageAnalysisInput) (PageRecognition, ModelMetadata, error) {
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
				if phase == "source inserted" {
					f.sources = []editing.Source{{ID: 99, Order: 1}}
				}
				original := recognitionOriginal("原文")
				if phase == "invalid output" {
					original.Content = ""
				}
				return PageRecognition{Items: []OriginalRecognition{original}}, ModelMetadata{}, nil
			})
			service, _ := NewService(f, f, model, nil)
			value, err := service.ExecuteAnalysis(context.Background(), call.ID)
			cancelled := strings.HasPrefix(phase, "cancelled")
			ignored := cancelled || phase == "new generation"
			if (err == nil) != ignored || value.Result != nil || f.finishes != 0 || f.writes != 0 || (f.failed == 0) != ignored {
				t.Fatal("changed or cancelled result was delivered", value, f.failed, f.finishes, err)
			}
			if cancelled && value.Status != "cancelled" {
				t.Fatal("cancelled receipt changed", value)
			}
			if phase == "new generation" && (value.Status != "running" || !value.QueuedAt.Equal(f.analysis.QueuedAt)) {
				t.Fatal("old execution answered for new task", value)
			}
		})
	}
}

func TestOriginalExtractionCompletionLogsSafeResultCount(t *testing.T) {
	logs := captureLogs(t)
	call := AnalysisTask{Base: tasks.Base{ID: 31, ProjectID: 2, InitiatedBy: 9, Status: "running", QueuedAt: time.UnixMilli(1)}, PageID: 1}
	const newText = "private newly detected sentinel"
	f := &analysisExecutionFixture{workflowFixture: &workflowFixture{page: analysisExecutionPage(), analysis: call, claimedCall: call}}
	model := analysisModel(func(context.Context, PageAnalysisInput) (PageRecognition, ModelMetadata, error) {
		return PageRecognition{Items: []OriginalRecognition{recognitionOriginal(newText)}}, ModelMetadata{Model: "isolated-model", PromptVersion: "test-prompt", RequestID: "isolated-request"}, nil
	})
	service, _ := NewService(f, f, model, nil)
	result, err := service.ExecuteAnalysis(context.Background(), call.ID)
	if err != nil || result.Status != "succeeded" {
		t.Fatal(result, err)
	}
	var entry map[string]any
	if err = json.Unmarshal(logs.Bytes(), &entry); err != nil {
		t.Fatal("completion log is not structured", logs.String(), err)
	}
	if entry["msg"] != "analysis completed" || entry["items"] != float64(1) || entry["prompt_version"] != "test-prompt" || entry["image_bytes"] != float64(5) {
		t.Fatal("result statistics missing", entry)
	}
	if strings.Contains(logs.String(), newText) {
		t.Fatal("original text leaked into completion statistics")
	}
}

func TestOriginalExtractionRejectsBlankDetectedTextWithoutInventingContent(t *testing.T) {
	for _, blank := range []string{"", " \n\t　"} {
		t.Run(map[bool]string{true: "empty", false: "unicode whitespace"}[blank == ""], func(t *testing.T) {
			logs := captureLogs(t)
			call := AnalysisTask{Base: tasks.Base{ID: 31, ProjectID: 2, InitiatedBy: 9, Status: "running", QueuedAt: time.UnixMilli(1)},
				PageID: 1}
			f := &analysisExecutionFixture{workflowFixture: &workflowFixture{page: analysisExecutionPage(), analysis: call, claimedCall: call}}
			attempts := 0
			model := analysisModel(func(_ context.Context, input PageAnalysisInput) (PageRecognition, ModelMetadata, error) {
				attempts++
				return PageRecognition{Items: []OriginalRecognition{recognitionOriginal(blank)}}, ModelMetadata{Model: "test-model", PromptVersion: "source-extraction-v19", RequestID: "provider-request"}, nil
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
func TestOriginalExtractionRetriesFixedInputWithinOneSharedAttemptBudget(t *testing.T) {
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
			call := AnalysisTask{Base: tasks.Base{ID: 31, ProjectID: 2, InitiatedBy: 9, Status: "running", QueuedAt: time.UnixMilli(1)}, PageID: 1}
			f := &analysisExecutionFixture{workflowFixture: &workflowFixture{page: analysisExecutionPage(), analysis: call, claimedCall: call}}
			attempts := 0
			var firstInput PageAnalysisInput
			model := analysisModel(func(_ context.Context, input PageAnalysisInput) (PageRecognition, ModelMetadata, error) {
				attempts++
				if attempts == 1 {
					firstInput = input
				} else if !reflect.DeepEqual(input, firstInput) {
					t.Fatal("retry changed the task instead of resubmitting the same input")
				}
				if attempts == 1 && tc.first != nil {
					return PageRecognition{}, ModelMetadata{RequestID: "attempt-1"}, tc.first
				}
				businessAttempt := 1
				if tc.first != nil {
					businessAttempt++
				}
				if attempts == businessAttempt {
					return PageRecognition{Items: []OriginalRecognition{recognitionOriginal("")}}, ModelMetadata{RequestID: "blank-text"}, nil
				}
				return PageRecognition{Items: []OriginalRecognition{recognitionOriginal("新しい")}}, ModelMetadata{RequestID: "corrected-response"}, nil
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
			if value.Status != "succeeded" || value.Result == nil || len(value.Result.Items) != 1 || value.Result.Items[0].SourceID != nil || deref(value.Result.Items[0].Content) != "新しい" || f.finishes != 1 {
				t.Fatal("corrected complete page was not delivered", value)
			}
			if strings.Contains(logs.String(), "private saved original") || !strings.Contains(logs.String(), "original text is blank") {
				t.Fatal("attempt telemetry lost safety or cause", logs.String())
			}
		})
	}
}

func TestOriginalExtractionRejectsExistingEntriesAtAdmissionRetryAndCapture(t *testing.T) {
	for _, source := range []editing.Source{
		{ID: 7, Order: 1, Raw: "saved original"},
		{ID: 7, Order: 1, Raw: ""},
		{ID: 7, Order: 1, Raw: "", X: new(0.2), Y: new(0.3), Translation: &editing.Translation{ID: 8, Content: "existing translation"}, Proof: &editing.Proof{ID: 9, Content: "existing proof"}},
		{ID: 7, Order: 1, Requirement: "separator"},
	} {
		for _, boundary := range []string{"admission", "retry", "capture"} {
			t.Run(fmt.Sprintf("%s/%+v", boundary, source), func(t *testing.T) {
				call := AnalysisTask{Base: tasks.Base{ID: 31, ProjectID: 2, InitiatedBy: 9, Status: tasks.StatusFailed, QueuedAt: time.UnixMilli(1)}, PageID: 1}
				f := &analysisExecutionFixture{workflowFixture: &workflowFixture{page: analysisExecutionPage(), analysis: call, sources: []editing.Source{source}}}
				model := analysisModel(func(context.Context, PageAnalysisInput) (PageRecognition, ModelMetadata, error) {
					t.Fatal("nonempty page reached model")
					return PageRecognition{}, ModelMetadata{}, nil
				})
				service, _ := NewService(f, f, model, nil)
				actor := biz.Actor{ID: 9}
				var err error
				switch boundary {
				case "admission":
					// The admission fixture implements page lookup independently of execution.
					admissionFixture := &independentAnalysisFixture{workflowFixture: f.workflowFixture}
					service, _ = NewService(admissionFixture, f, model, nil)
					_, err = service.Analyze(context.Background(), Admission{Actor: actor, CanEditSource: true}, 1)
				case "retry":
					_, _, err = service.RetryAnalysisBatch(context.Background(), actor, []int64{call.ID}, tasks.Admission{})
				case "capture":
					f.analysis.Status = tasks.StatusRunning
					f.claimedCall = f.analysis
					_, err = service.ExecuteAnalysis(context.Background(), call.ID)
				}
				var failure *biz.Error
				if !errors.As(err, &failure) || failure.Code != biz.CodeInvalid || !strings.Contains(failure.Message, "无条目") || len(f.groups) != 0 || f.taskJobs != 0 || f.writes != 0 || f.finishes != 0 {
					t.Fatal("nonempty page bypassed initialization boundary", boundary, err, f)
				}
			})
		}
	}
}

func TestOriginalExtractionRejectsPageFilledWhileQueued(t *testing.T) {
	f := &analysisExecutionFixture{workflowFixture: &workflowFixture{page: analysisExecutionPage()}}
	admissionFixture := &independentAnalysisFixture{workflowFixture: f.workflowFixture}
	model := analysisModel(func(context.Context, PageAnalysisInput) (PageRecognition, ModelMetadata, error) {
		t.Fatal("page filled while queued reached model")
		return PageRecognition{}, ModelMetadata{}, nil
	})
	service, _ := NewService(admissionFixture, f, model, nil)
	call, err := service.Analyze(context.Background(), Admission{Actor: biz.Actor{ID: 9}, CanEditSource: true}, 1)
	if err != nil || call.Status != tasks.StatusQueued {
		t.Fatal("empty page was not admitted", call, err)
	}
	f.sources = []editing.Source{{ID: 7, Order: 1, Raw: ""}}
	f.analysis.Status = tasks.StatusRunning
	f.analysis.QueuedAt = time.UnixMilli(1)
	f.claimedCall = f.analysis
	service, _ = NewService(f, f, model, nil)
	value, err := service.ExecuteAnalysis(context.Background(), call.ID)
	var failure *biz.Error
	if !errors.As(err, &failure) || failure.Code != biz.CodeInvalid || value.Result != nil || f.failed != 1 || f.finishes != 0 || f.writes != 0 {
		t.Fatal("queued page bypassed execution eligibility", value, err)
	}
}

func TestOriginalExtractionStopsRetryAfterCancellation(t *testing.T) {
	call := AnalysisTask{Base: tasks.Base{ID: 31, ProjectID: 2, InitiatedBy: 9, Status: "running", QueuedAt: time.UnixMilli(1)}, PageID: 1}
	f := &analysisExecutionFixture{workflowFixture: &workflowFixture{page: analysisExecutionPage(), analysis: call, claimedCall: call}}
	attempts := 0
	model := analysisModel(func(context.Context, PageAnalysisInput) (PageRecognition, ModelMetadata, error) {
		attempts++
		f.analysis.Status = "cancelled"
		return PageRecognition{}, ModelMetadata{}, nil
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
			model := analysisModel(func(context.Context, PageAnalysisInput) (PageRecognition, ModelMetadata, error) {
				called = append(called, time.Now())
				return PageRecognition{}, ModelMetadata{RequestID: "temporary-failure"}, &RetryableModelError{Cause: errors.New("model returned HTTP 429")}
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
		{"classified protocol defect wrapped in private context", fmt.Errorf("%s: %w", private, ModelOutputCodeFence), "Markdown code fence"},
		{"other protocol defect", fmt.Errorf("%w: %s", ErrInvalidModelOutput, private), "required output contract"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logs := captureLogs(t)
			call := AnalysisTask{Base: tasks.Base{ID: 31, ProjectID: 2, InitiatedBy: 9, Status: "running", QueuedAt: time.UnixMilli(1)}, PageID: 1}
			f := &analysisExecutionFixture{workflowFixture: &workflowFixture{page: analysisExecutionPage(), analysis: call, claimedCall: call}}
			attempts := 0
			model := analysisModel(func(_ context.Context, input PageAnalysisInput) (PageRecognition, ModelMetadata, error) {
				attempts++
				return PageRecognition{}, ModelMetadata{}, tc.cause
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
			f := &analysisExecutionFixture{workflowFixture: &workflowFixture{page: analysisExecutionPage(), analysis: call, claimedCall: call}}
			attempts := 0
			model := analysisModel(func(context.Context, PageAnalysisInput) (PageRecognition, ModelMetadata, error) {
				attempts++
				f.analysis.QueuedAt = call.QueuedAt.Add(time.Millisecond)
				// nil means syntactically valid output with invalid empty text.
				return PageRecognition{Items: []OriginalRecognition{recognitionOriginal("")}}, ModelMetadata{}, cause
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
