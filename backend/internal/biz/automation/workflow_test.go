package automation

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/editing"
	"poncis/backend/internal/biz/tasks"
)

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
