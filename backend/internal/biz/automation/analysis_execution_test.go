package automation

import (
	"context"
	"encoding/json"
	"io"
	"reflect"
	"strings"
	"testing"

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
	failed  int
	retried AnalysisTask
}

func (f *analysisExecutionFixture) Within(ctx context.Context, _ int64, run func(Writer) error) error {
	return run(f)
}
func (f *analysisExecutionFixture) Asset(context.Context, int64) (delivery.Asset, error) {
	return delivery.Asset{Status: "ready", AccessState: "open", ContentType: new("image/png")}, nil
}
func (f *analysisExecutionFixture) Open(context.Context, delivery.ObjectRef) (io.ReadCloser, error) {
	return io.NopCloser(strings.NewReader("image")), nil
}
func (f *analysisExecutionFixture) FailAnalysis(context.Context, int64) (bool, error) {
	if f.analysis.Status != "running" {
		return false, nil
	}
	f.failed++
	f.analysis.Status = "failed"
	return true, nil
}
func (f *analysisExecutionFixture) ChangeAnalysis(_ context.Context, task AnalysisTask, retry bool) (AnalysisTask, error) {
	if !retry {
		return f.workflowFixture.ChangeAnalysis(context.Background(), task, false)
	}
	task.ID++
	task.RetryCount++
	task.Status = "queued"
	task.Snapshot, task.Result = AnalysisSnapshot{}, nil
	f.retried = task
	return task, nil
}
func analysisExecutionPage() editing.PageState {
	state := admittedPage()
	state.Page.Kind, state.Page.AssetID = "image", new(int64(7))
	return state
}

func TestOriginalExtractionExecutionCapturesAllSavedEntriesAndReturnsOnlyTransientResult(t *testing.T) {
	for _, empty := range []bool{false, true} {
		t.Run(map[bool]string{false: "existing plus new", true: "empty page"}[empty], func(t *testing.T) {
			call := AnalysisTask{Base: tasks.Base{ID: 31, ProjectID: 2, InitiatedBy: 9, Status: "running"},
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
					items = []Item{analysisItem("new", 2, nil, "新原文"), analysisItem("saved", 1, new(int64(7)), "订正后的原文更完整"), analysisItem("completed", 3, new(int64(8)), "新たに読めた原文")}
				}
				return ModelResult{Items: items}, ModelMetadata{}, nil
			})
			s, _ := NewService(f, f, model, nil)
			value, err := s.ExecuteAnalysis(context.Background(), 31)
			if err != nil || value.Status != "succeeded" || value.Mode != "text" || value.Result == nil || f.analysis.Result != nil || len(f.analysis.Snapshot.Sources) != 0 || f.failed != 0 || f.writes != 0 || f.finishes != 1 {
				t.Fatal("recognition wrote business content or lost transient output", value, f, err)
			}
			if !empty && (len(value.Result.Items) != 3 || value.Result.Items[0].ItemKey != "saved" || value.Result.Items[1].SourceID != nil || value.Result.Items[2].SourceID == nil || *value.Result.Items[2].SourceID != 8 || deref(value.Result.Items[0].Content) != "订正后的原文更完整" || f.sources[0].Raw != "saved") {
				t.Fatal("missing or unordered complete page", value.Result)
			}
		})
	}
}

func TestOriginalExtractionUsesCanonicalMarkerCoordinates(t *testing.T) {
	call := AnalysisTask{Base: tasks.Base{ID: 31, ProjectID: 2, InitiatedBy: 9, Status: "running"},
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
		return ModelResult{Items: []Item{discovered, existing}}, ModelMetadata{}, nil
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

func TestOriginalExtractionRejectsInvalidCompletionAndDropsCancelledLateOutput(t *testing.T) {
	for _, phase := range []string{"cancelled before capture", "cancelled during model", "incomplete output", "image replaced", "existing position moved", "existing relative order changed"} {
		t.Run(phase, func(t *testing.T) {
			call := AnalysisTask{Base: tasks.Base{ID: 31, ProjectID: 2, InitiatedBy: 9, Status: "running"},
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
			cancelled := strings.HasPrefix(phase, "cancelled")
			if (err == nil) != cancelled || value.Result != nil || f.finishes != 0 || f.writes != 0 || (f.failed == 0) != cancelled {
				t.Fatal("invalid or cancelled result was delivered", value, f.failed, f.finishes, err)
			}
			if cancelled && value.Status != "cancelled" {
				t.Fatal("cancelled receipt changed", value)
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
			if err != nil || call.Mode != "text" || len(f.groups) != 1 || f.groups[0].Mode != "text" {
				t.Fatal("default was not normalized", call, f.groups, err)
			}
		} else if err == nil || len(f.groups) != 0 || f.analysisJobs != 0 {
			t.Fatal("removed mode was admitted", mode, call, err)
		}
	}
}

func TestOriginalExtractionRetryCreatesNewTextTaskFromLegacyMode(t *testing.T) {
	for _, scope := range []string{"page", "project"} {
		call := AnalysisTask{Base: tasks.Base{ID: 31, ProjectID: 2, InitiatedBy: 9, Status: "failed", RetryCount: 2},
			PageID: 1,
			Mode:   "markers",
			Scope:  scope}
		f := &analysisExecutionFixture{workflowFixture: &workflowFixture{page: analysisExecutionPage(), analysis: call}}
		s, _ := NewService(f, f, nil, nil)
		ids, groupID, err := s.RetryAnalysisBatch(context.Background(), biz.Actor{ID: 9}, []int64{31}, tasks.Record{})
		if err != nil || !reflect.DeepEqual(ids, []int64{32}) || groupID != 1 || !reflect.DeepEqual(f.analysis, call) || f.retried.Mode != "text" || f.retried.Status != "queued" || f.retried.RetryCount != 3 || len(f.groups) != 1 || f.groups[0].Mode != "text" || f.groups[0].Scope != scope || f.analysisJobs != 1 {
			t.Fatal("retry revived removed operation or mutated old task", ids, f.retried, f.groups, err)
		}
	}
}

func TestOriginalExtractionCompletionLogsSafeCoverageCounts(t *testing.T) {
	logs := captureLogs(t)
	call := AnalysisTask{Base: tasks.Base{ID: 31, ProjectID: 2, InitiatedBy: 9, Status: "running"},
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

func TestOriginalExtractionRejectsBlankCapturedTextWithoutCommittingSuccess(t *testing.T) {
	for _, blank := range []string{"", " \n\t　"} {
		t.Run(map[bool]string{true: "empty", false: "unicode whitespace"}[blank == ""], func(t *testing.T) {
			logs := captureLogs(t)
			call := AnalysisTask{Base: tasks.Base{ID: 31, ProjectID: 2, InitiatedBy: 9, Status: "running"},
				PageID: 1,
				Mode:   "text"}
			f := &analysisExecutionFixture{workflowFixture: &workflowFixture{page: analysisExecutionPage(), analysis: call, claimedCall: call, sources: []editing.Source{{ID: 7, Order: 1, Raw: ""}}}}
			model := analysisModel(func(context.Context, PageAnalysisInput) (ModelResult, ModelMetadata, error) {
				return ModelResult{Items: []Item{analysisItem("still blank", 1, new(int64(7)), blank)}}, ModelMetadata{PromptVersion: "source-extraction-v10"}, nil
			})
			s, _ := NewService(f, f, model, nil)
			value, err := s.ExecuteAnalysis(context.Background(), 31)
			if err == nil || value.Result != nil || f.analysis.Status != "failed" || f.failed != 1 || f.finishes != 0 || f.writes != 0 || strings.Contains(logs.String(), "analysis completed") {
				t.Fatal("blank extraction falsely committed or delivered success", value, f.analysis, f.failed, logs.String(), err)
			}
		})
	}
}
