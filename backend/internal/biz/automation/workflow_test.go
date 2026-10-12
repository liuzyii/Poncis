package automation

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/editing"
)

type translationModel func(context.Context, TranslationInput) (ModelResult, ModelMetadata, error)

func (f translationModel) GenerateTranslations(ctx context.Context, in TranslationInput) (ModelResult, ModelMetadata, error) {
	return f(ctx, in)
}

type workflowFixture struct {
	Repository
	Writer
	page                 editing.PageState
	sources              []editing.Source
	currentPairs         map[int64]editing.Pair
	task                 PrefillTask
	analysis             AnalysisTask
	claimed              PrefillTask
	claimedCall          AnalysisTask
	locked               bool
	events               []string
	input                Input
	writes               int
	finishes             int
	stages               int
	lockTaskCalls        int
	finishOnCheck        bool
	controls             int
	analysisJobs         int
	taskJobs             int
	taskBatchJobs        int
	emptyDiscovery       bool
	emptyDiscoveryErr    error
	emptyDiscoveryChecks int
	checkedVersion       editing.FileVersion
}

func (f *workflowFixture) Within(ctx context.Context, _ int64, run func(Writer) error) error {
	return run(f)
}
func (f *workflowFixture) LanguagePair(context.Context, int64, int64) (LanguagePair, error) {
	return LanguagePair{ProjectID: 2, Source: "ja", Target: "zh-CN"}, nil
}
func (f *workflowFixture) Operation(_ context.Context, _, _ int64, _, _ string, _ any, run func() ([]int64, error)) ([]int64, error) {
	return run()
}
func (f *workflowFixture) Pages(context.Context, int64, *int64) ([]editing.File, error) {
	return []editing.File{f.page.File}, nil
}
func (f *workflowFixture) LockPage(context.Context, int64) (editing.PageState, error) {
	f.events = append(f.events, "lock")
	f.locked = true
	return f.page, nil
}
func (f *workflowFixture) LiveSources(context.Context, int64) ([]editing.Source, error) {
	f.events = append(f.events, "sources")
	if !f.locked {
		return nil, errors.New("sources must be frozen after their page lock")
	}
	return f.sources, nil
}
func (f *workflowFixture) EmptyDiscovery(_ context.Context, version editing.FileVersion) (bool, error) {
	if !f.locked {
		return false, errors.New("empty discovery must be checked after its page lock")
	}
	f.emptyDiscoveryChecks++
	f.checkedVersion = version
	return f.emptyDiscovery, f.emptyDiscoveryErr
}
func (f *workflowFixture) LoadForSource(_ context.Context, sourceID, _ int64) (editing.Pair, error) {
	return f.currentPairs[sourceID], nil
}
func (f *workflowFixture) CaptureContext(context.Context, int64, int64, int64) (TranslationContext, []TermReference, error) {
	return TranslationContext{}, nil, nil
}
func (f *workflowFixture) CreateTask(_ context.Context, _, _, _ int64, _ string, input Input) (PrefillTask, error) {
	f.input = input
	return PrefillTask{ID: 30}, nil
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
func (f *workflowFixture) FinishTask(_ context.Context, task PrefillTask, filled, skipped int, applied map[string]int64) error {
	f.finishes++
	f.task = task
	f.task.Status, f.task.FilledCount, f.task.SkippedCount, f.task.Applied = "succeeded", filled, skipped, applied
	return nil
}
func (f *workflowFixture) FinishAnalysis(_ context.Context, task AnalysisTask, filled, skipped int, applied map[string]int64) error {
	f.finishes++
	f.analysis = task
	f.analysis.Status, f.analysis.FilledCount, f.analysis.SkippedCount, f.analysis.Applied = "succeeded", filled, skipped, applied
	return nil
}
func (f *workflowFixture) StageTask(_ context.Context, task PrefillTask) error {
	f.stages++
	f.task = task
	f.task.Status = "awaiting_save"
	return nil
}
func (f *workflowFixture) StageAnalysis(_ context.Context, task AnalysisTask) error {
	f.stages++
	f.analysis = task
	f.analysis.Status = "awaiting_save"
	return nil
}
func (f *workflowFixture) Task(context.Context, int64) (PrefillTask, error) { return f.task, nil }
func (f *workflowFixture) Analysis(context.Context, int64) (AnalysisTask, error) {
	return f.analysis, nil
}
func (f *workflowFixture) RetryTask(_ context.Context, task PrefillTask) (PrefillTask, error) {
	f.controls++
	task.Status = "queued"
	return task, nil
}
func (f *workflowFixture) CancelTask(_ context.Context, task PrefillTask) (PrefillTask, error) {
	f.controls++
	task.Status = "cancelled"
	return task, nil
}
func (f *workflowFixture) ChangeAnalysis(_ context.Context, task AnalysisTask, retry bool) (AnalysisTask, error) {
	f.controls++
	task.Status = "cancelled"
	if retry {
		task.Status = "queued"
	}
	return task, nil
}
func (f *workflowFixture) EnqueueAnalysis(context.Context, int64) error {
	f.analysisJobs++
	return nil
}
func (f *workflowFixture) Store(context.Context, editing.Translation) (editing.Translation, error) {
	f.writes++
	return editing.Translation{}, nil
}
func (f *workflowFixture) StoreSource(context.Context, editing.SourceChange) (editing.Source, error) {
	f.writes++
	return editing.Source{}, nil
}
func admittedPage() editing.PageState {
	return editing.PageState{FileState: editing.FileState{File: editing.File{ID: 1, ProjectID: 2, Kind: "text", ActiveVersionID: new(int64(4))}},
		Version: editing.FileVersion{ID: 4, FileID: 1, ProjectID: 2, SourceSetVersion: 2}}
}

func TestPrefillAdmissionFreezesSourcesOnlyAfterWritablePageLock(t *testing.T) {
	for _, row := range []struct {
		name   string
		change func(*editing.PageState)
	}{
		{"current", func(*editing.PageState) {}},
		{"archived", func(p *editing.PageState) { p.File.Archived = true }},
		{"archived ancestor", func(p *editing.PageState) { p.AncestorsArchived = true }},
		{"historical", func(p *editing.PageState) { p.File.ActiveVersionID = new(int64(5)) }},
	} {
		t.Run(row.name, func(t *testing.T) {
			fixture := &workflowFixture{page: admittedPage(), sources: []editing.Source{{ID: 6, Content: "locked original", TextVersion: 2, Requirement: "required"}}}
			row.change(&fixture.page)
			service, err := NewService(fixture, nil, nil, translationModel(func(context.Context, TranslationInput) (ModelResult, ModelMetadata, error) {
				t.Fatal("admission called the model")
				return ModelResult{}, ModelMetadata{}, nil
			}))
			if err != nil {
				t.Fatal(err)
			}
			ids, err := service.Start(context.Background(), Admission{Actor: biz.Actor{ID: 9}, CanEditTranslation: true}, 2, "receipt", StartInput{TargetID: 3})
			if row.name != "current" {
				var failure *biz.Error
				if !errors.As(err, &failure) || failure.Code != biz.CodeConflict || !reflect.DeepEqual(fixture.events, []string{"lock"}) {
					t.Fatalf("unwritable page was admitted: %v, %v", err, fixture.events)
				}
				return
			}
			if err != nil || len(ids) != 1 || !reflect.DeepEqual(fixture.events, []string{"lock", "sources"}) || fixture.input.SourceSetVersion != 2 || len(fixture.input.Sources) != 1 || fixture.input.Sources[0].Source.TextVersion != 2 {
				t.Fatalf("snapshot was read before locking: %+v, %v, events=%v", fixture.input, err, fixture.events)
			}
		})
	}
}

func TestProjectPrefillReusesEmptyDiscoveryButSinglePageCanCorrectIt(t *testing.T) {
	for _, row := range []struct {
		name                  string
		cached                bool
		scope                 *int64
		sources               []editing.Source
		wantTasks, wantChecks int
	}{
		{name: "project reuses empty page", cached: true, wantChecks: 1},
		{name: "project admits undiscovered page", wantTasks: 1, wantChecks: 1},
		{name: "explicit page corrects missed discovery", cached: true, scope: new(int64(1)), wantTasks: 1},
		{name: "existing source is translated", cached: true, sources: []editing.Source{{ID: 6, Content: "原文", Requirement: "required"}}, wantTasks: 1},
	} {
		t.Run(row.name, func(t *testing.T) {
			fixture := &workflowFixture{page: admittedPage(), sources: row.sources, emptyDiscovery: row.cached}
			fixture.page.File.Kind = "image"
			fixture.page.Version.AssetID = new(int64(7))
			service, err := NewService(fixture, nil, nil, translationModel(func(context.Context, TranslationInput) (ModelResult, ModelMetadata, error) {
				t.Fatal("admission called a paid model")
				return ModelResult{}, ModelMetadata{}, nil
			}))
			if err != nil {
				t.Fatal(err)
			}
			ids, err := service.Start(context.Background(), Admission{Actor: biz.Actor{ID: 9}, CanEditSource: true, CanEditTranslation: true}, 2, "receipt", StartInput{TargetID: 3, ScopeFileID: row.scope})
			if err != nil || len(ids) != row.wantTasks || fixture.emptyDiscoveryChecks != row.wantChecks {
				t.Fatalf("tasks=%v checks=%d err=%v", ids, fixture.emptyDiscoveryChecks, err)
			}
			wantSingle, wantBatch := 0, 0
			if row.wantTasks > 0 {
				if row.scope == nil {
					wantBatch = 1
				} else {
					wantSingle = 1
				}
			}
			if fixture.taskJobs != wantSingle || fixture.taskBatchJobs != wantBatch {
				t.Fatalf("wrong page/batch enqueue: single=%d batch=%d", fixture.taskJobs, fixture.taskBatchJobs)
			}
			if row.wantChecks > 0 && fixture.checkedVersion != fixture.page.Version {
				t.Fatal("empty receipt was not checked against the locked current source set")
			}
		})
	}
}

func TestPrefillExistingSourcesOnlyAdmitsUnansweredOriginals(t *testing.T) {
	for _, scope := range []struct {
		name string
		file *int64
	}{{name: "project"}, {name: "single page", file: new(int64(1))}} {
		t.Run(scope.name, func(t *testing.T) {
			sources := []editing.Source{
				{ID: 11, Content: "未翻译原文", TextVersion: 2, Requirement: "required"},
				{ID: 12, Content: " \t\u3000\n", TextVersion: 1, Requirement: "required"},
				{ID: 13, Content: "忽略的原文", TextVersion: 1, Requirement: "ignored"},
				{ID: 14, Content: "分隔符", TextVersion: 1, Requirement: "separator"},
				{ID: 15, Content: "已有译文的原文", TextVersion: 3, Requirement: "required"},
				{ID: 16, Content: "只有空白译文的原文", TextVersion: 4, Requirement: "required"},
			}
			fixture := &workflowFixture{
				page:    admittedPage(),
				sources: sources,
				currentPairs: map[int64]editing.Pair{
					15: {Exists: true, Current: editing.Translation{ID: 60, Version: 5, Content: "已有译文"}},
					16: {Exists: true, Current: editing.Translation{ID: 61, Version: 3, Content: " \t\u3000\n"}},
				},
			}
			fixture.page.File.Kind = "image"
			fixture.page.Version.AssetID = new(int64(7))
			service, err := NewService(fixture, nil, nil, translationModel(func(context.Context, TranslationInput) (ModelResult, ModelMetadata, error) {
				t.Fatal("admission called a paid model")
				return ModelResult{}, ModelMetadata{}, nil
			}))
			if err != nil {
				t.Fatal(err)
			}
			ids, err := service.Start(context.Background(), Admission{Actor: biz.Actor{ID: 9}, CanEditSource: true, CanEditTranslation: true}, 2, "existing-only", StartInput{TargetID: 3, ScopeFileID: scope.file, ExistingSourcesOnly: true})
			want := []SourceInput{
				{Source: sources[0]},
				{Source: sources[5], Current: &CurrentText{ID: 61, Version: 3, Content: " \t\u3000\n"}},
			}
			if err != nil || !reflect.DeepEqual(ids, []int64{30}) || !reflect.DeepEqual(fixture.input.Sources, want) || fixture.input.InitialPage {
				t.Fatalf("only unanswered nonblank originals should be frozen in one task: ids=%v input=%+v err=%v", ids, fixture.input, err)
			}
			wantSingle, wantBatch := 0, 1
			if scope.file != nil {
				wantSingle, wantBatch = 1, 0
			}
			if fixture.taskJobs != wantSingle || fixture.taskBatchJobs != wantBatch || fixture.emptyDiscoveryChecks != 0 {
				t.Fatalf("wrong enqueue or discovery: single=%d batch=%d discovery=%d", fixture.taskJobs, fixture.taskBatchJobs, fixture.emptyDiscoveryChecks)
			}
		})
	}
}

func TestPrefillExistingSourcesOnlySkipsMissingOriginals(t *testing.T) {
	for _, scope := range []struct {
		name string
		file *int64
	}{{name: "project"}, {name: "single page", file: new(int64(1))}} {
		t.Run(scope.name, func(t *testing.T) {
			for _, row := range []struct {
				name    string
				sources []editing.Source
			}{
				{name: "no originals"},
				{name: "blank originals", sources: []editing.Source{{ID: 11, Requirement: "required"}, {ID: 12, Content: " \t\u3000\n", Requirement: "required"}}},
			} {
				t.Run(row.name, func(t *testing.T) {
					fixture := &workflowFixture{page: admittedPage(), sources: row.sources}
					fixture.page.File.Kind = "image"
					fixture.page.Version.AssetID = new(int64(7))
					service, err := NewService(fixture, nil, nil, translationModel(func(context.Context, TranslationInput) (ModelResult, ModelMetadata, error) {
						t.Fatal("admission called a paid model")
						return ModelResult{}, ModelMetadata{}, nil
					}))
					if err != nil {
						t.Fatal(err)
					}
					ids, err := service.Start(context.Background(), Admission{Actor: biz.Actor{ID: 9}, CanEditSource: true, CanEditTranslation: true}, 2, "existing-only", StartInput{TargetID: 3, ScopeFileID: scope.file, ExistingSourcesOnly: true})
					if err != nil || len(ids) != 0 || fixture.input.FileVersionID != 0 || fixture.taskJobs != 0 || fixture.taskBatchJobs != 0 || fixture.emptyDiscoveryChecks != 0 {
						t.Fatalf("missing originals must not admit OCR or prefill: ids=%v input=%+v jobs=%d/%d discovery=%d err=%v", ids, fixture.input, fixture.taskJobs, fixture.taskBatchJobs, fixture.emptyDiscoveryChecks, err)
					}
				})
			}
		})
	}
}

func TestPrefillExistingSourcesOnlyRejectsReplacement(t *testing.T) {
	for _, scope := range []struct {
		name string
		file *int64
	}{{name: "project"}, {name: "single page", file: new(int64(1))}} {
		t.Run(scope.name, func(t *testing.T) {
			fixture := &workflowFixture{
				page:         admittedPage(),
				sources:      []editing.Source{{ID: 11, Content: "原文", Requirement: "required"}},
				currentPairs: map[int64]editing.Pair{11: {Exists: true, Current: editing.Translation{ID: 60, Version: 5, Content: "人工译文"}}},
			}
			service, err := NewService(fixture, nil, nil, translationModel(func(context.Context, TranslationInput) (ModelResult, ModelMetadata, error) {
				t.Fatal("admission called a paid model")
				return ModelResult{}, ModelMetadata{}, nil
			}))
			if err != nil {
				t.Fatal(err)
			}
			ids, err := service.Start(context.Background(), Admission{Actor: biz.Actor{ID: 9}, CanEditSource: true, CanEditTranslation: true}, 2, "existing-only", StartInput{TargetID: 3, ScopeFileID: scope.file, ExistingSourcesOnly: true, Replace: []Replacement{{TranslationID: 60, ExpectedVersion: 5}}})
			var failure *biz.Error
			if !errors.As(err, &failure) || failure.Code != biz.CodeInvalid || len(ids) != 0 || fixture.input.FileVersionID != 0 || fixture.taskJobs != 0 || fixture.taskBatchJobs != 0 {
				t.Fatalf("existing-source mode must not replace a current translation: ids=%v jobs=%d/%d err=%v", ids, fixture.taskJobs, fixture.taskBatchJobs, err)
			}
		})
	}
}

func TestProjectPrefillDoesNotAdmitWorkAfterEmptyDiscoveryReadFails(t *testing.T) {
	failure := errors.New("receipt read failed")
	fixture := &workflowFixture{page: admittedPage(), emptyDiscoveryErr: failure}
	fixture.page.File.Kind = "image"
	fixture.page.Version.AssetID = new(int64(7))
	service, err := NewService(fixture, nil, nil, translationModel(func(context.Context, TranslationInput) (ModelResult, ModelMetadata, error) {
		t.Fatal("admission called a paid model")
		return ModelResult{}, ModelMetadata{}, nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	ids, err := service.Start(context.Background(), Admission{Actor: biz.Actor{ID: 9}, CanEditSource: true, CanEditTranslation: true}, 2, "receipt", StartInput{TargetID: 3})
	if !errors.Is(err, failure) || len(ids) != 0 || fixture.input.FileVersionID != 0 {
		t.Fatal("failed cache lookup still admitted a paid task", ids, err)
	}
}

func TestLatePrefillAndAnalysisCannotRewriteSucceededReceipts(t *testing.T) {
	source := editing.Source{ID: 6, Content: "原文", TextVersion: 1, Version: 1}
	result := &ModelResult{Items: []Item{{ItemKey: "line", SourceID: new(int64(6)), Content: new("原文"), Translation: "译文"}}}
	fixture := &workflowFixture{
		claimed:     PrefillTask{ID: 30, InitiatedBy: 9, Input: Input{Sources: []SourceInput{{Source: source}}}, Result: result},
		task:        PrefillTask{ID: 30, Status: "succeeded", FilledCount: 1},
		claimedCall: AnalysisTask{ID: 31, InitiatedBy: 9, Snapshot: AnalysisSnapshot{Sources: []editing.Source{source}}, Result: result},
		analysis:    AnalysisTask{ID: 31, Status: "succeeded", FilledCount: 1},
	}
	service, err := NewService(fixture, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := service.Run(context.Background(), 30); err != nil {
		t.Fatal(err)
	}
	if err := service.RunAnalysis(context.Background(), 31); err != nil {
		t.Fatal(err)
	}
	if fixture.writes != 0 || fixture.finishes != 0 || fixture.task.FilledCount != 1 || fixture.analysis.FilledCount != 1 {
		t.Fatal("late task rewrote current text or a terminal receipt")
	}
}

func TestPrefillNoWorkBranchPreservesTaskFinishedAfterPreflight(t *testing.T) {
	fixture := &workflowFixture{page: admittedPage(), finishOnCheck: true,
		claimed: PrefillTask{ID: 30, InitiatedBy: 9}, task: PrefillTask{ID: 30, ProjectID: 2, TargetID: 3, Status: "running",
			Input: Input{FileID: 1, FileVersionID: 4, SourceLanguage: "ja", TargetLanguage: "zh-CN", SourceSetVersion: 2}}}
	service, err := NewService(fixture, nil, nil, translationModel(func(context.Context, TranslationInput) (ModelResult, ModelMetadata, error) {
		t.Fatal("finished task reached the model")
		return ModelResult{}, ModelMetadata{}, nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	if err := service.Run(context.Background(), 30); err != nil || fixture.finishes != 0 || fixture.task.Status != "succeeded" {
		t.Fatal("empty-work closure rewrote a concurrently finished task", err)
	}
}

func TestTaskControlsUseLockedStateAndInitiatorBeforeWriting(t *testing.T) {
	for _, action := range []struct {
		name     string
		retry    bool
		analysis bool
		call     func(*Service, biz.Actor) error
	}{
		{"retry prefill", true, false, func(s *Service, actor biz.Actor) error {
			_, err := s.Retry(context.Background(), actor, 30)
			return err
		}},
		{"cancel prefill", false, false, func(s *Service, actor biz.Actor) error {
			_, err := s.Cancel(context.Background(), actor, 30)
			return err
		}},
		{"retry analysis", true, true, func(s *Service, actor biz.Actor) error {
			_, err := s.ChangeAnalysis(context.Background(), actor, 31, true)
			return err
		}},
		{"cancel analysis", false, true, func(s *Service, actor biz.Actor) error {
			_, err := s.ChangeAnalysis(context.Background(), actor, 31, false)
			return err
		}},
	} {
		t.Run(action.name, func(t *testing.T) {
			for _, row := range []struct {
				name   string
				actor  biz.Actor
				status string
			}{
				{"initiator", biz.Actor{ID: 9}, "failed"},
				{"admin", biz.Actor{ID: 8, Admin: true}, "failed"},
				{"other member", biz.Actor{ID: 8}, "failed"},
				{"queued", biz.Actor{ID: 9}, "queued"},
				{"running", biz.Actor{ID: 9}, "running"},
				{"awaiting save", biz.Actor{ID: 9}, "awaiting_save"},
				{"succeeded", biz.Actor{ID: 9}, "succeeded"},
				{"cancelled", biz.Actor{ID: 9}, "cancelled"},
			} {
				t.Run(row.name, func(t *testing.T) {
					fixture := &workflowFixture{page: admittedPage(), task: PrefillTask{ID: 30, InitiatedBy: 9, Status: row.status},
						analysis: AnalysisTask{ID: 31, InitiatedBy: 9, Status: row.status}}
					service, err := NewService(fixture, nil, nil, nil)
					if err != nil {
						t.Fatal(err)
					}
					code := biz.Code("")
					if row.actor.ID != 9 && !row.actor.Admin {
						code = biz.CodeForbidden
					} else if (action.retry && row.status != "failed") || (!action.retry && row.status == "succeeded") {
						code = biz.CodeConflict
					}
					err = action.call(service, row.actor)
					if code != "" {
						var failure *biz.Error
						if !errors.As(err, &failure) || failure.Code != code || fixture.controls != 0 || fixture.analysisJobs != 0 {
							t.Fatalf("rejected control changed state: %v, writes=%d, jobs=%d", err, fixture.controls, fixture.analysisJobs)
						}
						return
					}
					jobs := 0
					if action.analysis && action.retry {
						jobs = 1
					}
					if err != nil || fixture.controls != 1 || fixture.analysisJobs != jobs {
						t.Fatalf("accepted control did not run exactly once: %v, writes=%d, jobs=%d", err, fixture.controls, fixture.analysisJobs)
					}
				})
			}
		})
	}
}

type receiptFixture struct {
	*workflowFixture
	t             *testing.T
	key           any
	responseSaves int
	failures      int
	responseErr   error
	failureErr    error
}

func (f *receiptFixture) checkReceiptContext(ctx context.Context) {
	f.t.Helper()
	deadline, bounded := ctx.Deadline()
	if ctx.Err() != nil || !bounded || time.Until(deadline) <= 0 || time.Until(deadline) > 5*time.Second || ctx.Value(f.key) != "worker value" {
		f.t.Fatal("task receipt lost its bounded live context or worker values", ctx.Err(), deadline)
	}
}

func (f *receiptFixture) Within(ctx context.Context, actor int64, run func(Writer) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return run(f)
}

func (f *receiptFixture) LoadSource(context.Context, int64) (editing.SourcePage, error) {
	return editing.SourcePage{Source: f.task.Input.Sources[0].Source, CurrentVersion: true}, nil
}

func (f *receiptFixture) SaveTaskResponse(ctx context.Context, _ int64, result ModelResult, _ ModelMetadata) (PrefillTask, error) {
	f.checkReceiptContext(ctx)
	f.responseSaves++
	if f.responseErr != nil {
		return PrefillTask{}, f.responseErr
	}
	f.task.Result = &result
	return f.task, nil
}

func (f *receiptFixture) FailTask(ctx context.Context, id int64, code string) error {
	f.checkReceiptContext(ctx)
	if id != f.task.ID {
		f.t.Fatal("failure receipt lost its task identity", id)
	}
	f.failures++
	f.task.Status, f.task.Error = "failed", new(code)
	return f.failureErr
}

func (f *receiptFixture) FailAnalysis(ctx context.Context, id int64, code string) error {
	f.checkReceiptContext(ctx)
	if id != f.analysis.ID {
		f.t.Fatal("failure receipt lost its analysis identity", id)
	}
	f.failures++
	f.analysis.Status, f.analysis.Error = "failed", new(code)
	return f.failureErr
}

func TestAutomationFailureRetainsCauseWhenReceiptAlsoFails(t *testing.T) {
	for _, analysis := range []bool{false, true} {
		t.Run(fmt.Sprintf("analysis=%t", analysis), func(t *testing.T) {
			cause := errors.New("synthetic inference failure")
			receiptErr := errors.New("synthetic receipt connection failure")
			key := new(int)
			ctx, cancel := context.WithCancel(context.WithValue(context.Background(), key, "worker value"))
			cancel()
			fixture := &receiptFixture{workflowFixture: &workflowFixture{task: PrefillTask{ID: 7}, analysis: AnalysisTask{ID: 7}},
				t: t, key: key, failureErr: receiptErr}
			service := &Service{repository: fixture}
			var err error
			if analysis {
				err = service.failAnalysis(ctx, fixture.analysis, "model_failed", cause)
			} else {
				err = service.failTask(ctx, fixture.task, "model_failed", cause)
			}
			code := fixture.task.Error
			if analysis {
				code = fixture.analysis.Error
			}
			if !errors.Is(err, cause) || !errors.Is(err, receiptErr) || fixture.failures != 1 || code == nil || *code != "model_failed" {
				t.Fatal("inference failure or attributed receipt failure was hidden", err)
			}
		})
	}
}

func TestInterruptedPrefillRetainsPaidResponseWithoutSubmittingText(t *testing.T) {
	for _, success := range []bool{false, true} {
		t.Run(fmt.Sprintf("response=%t", success), func(t *testing.T) {
			key := new(int)
			ctx, cancel := context.WithCancel(context.WithValue(context.Background(), key, "worker value"))
			defer cancel()
			input := Input{FileID: 1, FileVersionID: 4, SourceSetVersion: 2, SourceLanguage: "ja", TargetLanguage: "zh-CN", Sources: []SourceInput{{Source: editing.Source{ID: 6, TextVersion: 1, Content: "原文"}}}}
			task := PrefillTask{ID: 30, ProjectID: 2, TargetID: 3, InitiatedBy: 9, Status: "running", Input: input}
			fixture := &receiptFixture{workflowFixture: &workflowFixture{page: admittedPage(), claimed: task, task: task}, t: t, key: key}
			modelCalls := 0
			model := translationModel(func(context.Context, TranslationInput) (ModelResult, ModelMetadata, error) {
				modelCalls++
				cancel()
				if !success {
					return ModelResult{}, ModelMetadata{}, context.Canceled
				}
				return ModelResult{Items: []Item{{ItemKey: "1", SourceID: new(int64(6)), Translation: "译文"}}}, ModelMetadata{Model: "synthetic"}, nil
			})
			service, err := NewService(fixture, nil, nil, model)
			if err != nil {
				t.Fatal(err)
			}
			// Invoke the worker body directly so its receipt cleanup is observed before return.
			err = service.runPrefill(ctx, task.ID)
			if !errors.Is(err, context.Canceled) || modelCalls != 1 || fixture.failures != 1 || fixture.task.Status != "failed" || fixture.writes != 0 || fixture.finishes != 0 {
				t.Fatal("interrupted inference left a running receipt or submitted text", err, fixture.task, fixture.writes, fixture.finishes)
			}
			if success != (fixture.task.Result != nil) || fixture.responseSaves != map[bool]int{false: 0, true: 1}[success] {
				t.Fatal("interrupted inference lost its already-arrived paid answer", fixture.task.Result, fixture.responseSaves)
			}
		})
	}
}

func TestInterruptedAnalysisRecordsFailureWithWorkerValues(t *testing.T) {
	key := new(int)
	ctx, cancel := context.WithCancel(context.WithValue(context.Background(), key, "worker value"))
	cancel()
	fixture := &receiptFixture{workflowFixture: &workflowFixture{analysis: AnalysisTask{ID: 31, Status: "running"}}, t: t, key: key}
	service, err := NewService(fixture, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	err = service.failAnalysis(ctx, fixture.analysis, "model_failed", context.Canceled)
	if !errors.Is(err, context.Canceled) || fixture.failures != 1 || fixture.analysis.Status != "failed" {
		t.Fatal("interrupted analysis remained running", fixture.analysis, err)
	}
}

func TestResponseReceiptFailureEndsPrefillWithoutAnImplicitPaidRetry(t *testing.T) {
	key := new(int)
	ctx := context.WithValue(context.Background(), key, "worker value")
	task := PrefillTask{ID: 30, ProjectID: 2, TargetID: 3, InitiatedBy: 9, Status: "running", Input: Input{
		FileID: 1, FileVersionID: 4, SourceSetVersion: 2, SourceLanguage: "ja", TargetLanguage: "zh-CN",
		Sources: []SourceInput{{Source: editing.Source{ID: 6, TextVersion: 1, Content: "原文"}}},
	}}
	saveFailure := errors.New("synthetic response receipt failure")
	fixture := &receiptFixture{workflowFixture: &workflowFixture{page: admittedPage(), claimed: task, task: task}, t: t, key: key, responseErr: saveFailure}
	calls := 0
	model := translationModel(func(context.Context, TranslationInput) (ModelResult, ModelMetadata, error) {
		calls++
		return ModelResult{Items: []Item{{ItemKey: "1", SourceID: new(int64(6)), Translation: "译文"}}}, ModelMetadata{}, nil
	})
	service, err := NewService(fixture, nil, nil, model)
	if err != nil {
		t.Fatal(err)
	}
	if err = service.runPrefill(ctx, task.ID); !errors.Is(err, saveFailure) || fixture.task.Status != "failed" || fixture.task.Error == nil || *fixture.task.Error != "response_save_failed" || calls != 1 || fixture.failures != 1 || fixture.responseSaves != 1 || fixture.writes != 0 {
		t.Fatal("response receipt failure left a running paid task", err, fixture.task, calls, fixture.failures)
	}
}
