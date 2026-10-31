package automation

import (
	"context"
	"errors"
	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/delivery"
	"poncis/backend/internal/biz/editing"
	"poncis/backend/internal/biz/tasks"
	"reflect"
	"testing"
)

func TestProjectAnalysisRecordsOneOrderedGroupPerSubmission(t *testing.T) {
	f := newProjectAnalysisFixture(3, 1)
	service := projectAnalysisService(t, f)
	admission := Admission{Actor: biz.Actor{ID: 9}, CanEditSource: true}
	ids, err := service.AnalyzeProject(context.Background(), admission, 2)
	want := []tasks.Admission{{Kind: "analysis", Scope: "project", ProjectID: 2, ActorID: 9,
		Drafts: []tasks.Draft{{ProjectID: 2, PageID: 3}, {ProjectID: 2, PageID: 1}}}}
	if err != nil || !reflect.DeepEqual(f.groups, want) || !reflect.DeepEqual(f.batches, [][]int64{ids}) {
		t.Fatalf("one admitted action must record one ordered group: groups=%+v ids=%v err=%v", f.groups, ids, err)
	}
	if submitted, err := service.AnalyzeProject(context.Background(), admission, 2); err != nil ||
		reflect.DeepEqual(submitted, ids) || len(f.groups) != 2 {
		t.Fatalf("separate submissions reused work: ids=%v groups=%+v err=%v", submitted, f.groups, err)
	}
}

func TestAnalysisGroupAdmissionPropagatesRecordFailureAndSkipsEmptyBatch(t *testing.T) {
	f := newProjectAnalysisFixture()
	service := projectAnalysisService(t, f)
	admission := Admission{Actor: biz.Actor{ID: 9}, CanEditSource: true}
	if ids, err := service.AnalyzeProject(context.Background(), admission, 2); err != nil || len(ids) != 0 || len(f.groups) != 0 {
		t.Fatal("empty receipt created a parent", ids, f.groups, err)
	}
	f = newProjectAnalysisFixture(1)
	f.groupError = errors.New("parent write failed")
	if _, err := projectAnalysisService(t, f).AnalyzeProject(context.Background(), admission, 2); !errors.Is(err, f.groupError) {
		t.Fatal("failed parent was accepted as success", err)
	}
}

func TestPageAnalysisRecordsPageScopeAfterAdmission(t *testing.T) {
	f := &independentAnalysisFixture{workflowFixture: &workflowFixture{page: admittedPage()}}
	f.page.Page.Kind, f.page.Page.AssetID = "image", new(int64(7))
	service, err := NewService(f, f, f, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.Analyze(context.Background(), Admission{Actor: biz.Actor{ID: 9}, CanEditSource: true}, 1)
	want := []tasks.Admission{{Kind: "analysis", Scope: "page", ProjectID: 2, PageID: 1, ActorID: 9,
		Drafts: []tasks.Draft{{ProjectID: 2, PageID: 1}}}}
	if err != nil || !reflect.DeepEqual(f.groups, want) || f.taskJobs != 1 || f.analysis.Status != "queued" {
		t.Fatal("wrong page group or queue admission", f.groups, f.taskJobs, err)
	}
}

func TestPrefillRecordsItsActualScopeAndDoesNotRecordAnEmptyAdmission(t *testing.T) {
	for _, page := range []bool{false, true} {
		f := &workflowFixture{page: admittedPage(), sources: []editing.Source{{ID: 6, Raw: "original", Requirement: "required"}}}
		service, err := NewService(f, nil, nil, translationModel(func(context.Context, TranslationInput) (ModelResult, ModelMetadata, error) {
			t.Fatal("admission must not call inference")
			return ModelResult{}, ModelMetadata{}, nil
		}))
		if err != nil {
			t.Fatal(err)
		}
		input := StartInput{}
		want := tasks.Admission{Kind: "prefill", Scope: "project", ProjectID: 2, ActorID: 9, Drafts: []tasks.Draft{{ProjectID: 2, PageID: 1}}}
		if page {
			input.ScopePageID, want.Scope, want.PageID = new(int64(1)), "page", 1
		}
		admission := Admission{Actor: biz.Actor{ID: 9}, CanEditTranslation: true}
		if _, err := service.Start(context.Background(), admission, 2, input); err != nil || !reflect.DeepEqual(f.groups, []tasks.Admission{want}) {
			t.Fatal("wrong prefill scope", f.groups, err)
		}
		f.sources, f.groups = nil, nil
		if ids, err := service.Start(context.Background(), admission, 2, input); err != nil || len(ids) != 0 || len(f.groups) != 0 {
			t.Fatal("empty prefill recorded a group", ids, f.groups, err)
		}
	}
}

type independentAnalysisFixture struct {
	*workflowFixture
	PageAnalyzer
	delivery.ObjectStore
}

func (f *independentAnalysisFixture) Within(ctx context.Context, run func(Writer) error) error {
	return run(f)
}
func (f *independentAnalysisFixture) Page(context.Context, int64) (editing.Page, error) {
	return f.page.Page, nil
}
func (*independentAnalysisFixture) SourceLanguage(context.Context, int64) (string, error) {
	return "ja", nil
}
func (f *independentAnalysisFixture) Analysis(context.Context, int64) (AnalysisTask, error) {
	return f.analysis, nil
}

// The fake captures current pages independently for each submission.
type projectAnalysisFixture struct {
	*independentAnalysisFixture
	pages          []editing.Page
	states         map[int64]editing.PageState
	lines          map[int64][]editing.Source
	created        []AnalysisTask
	batches        [][]int64
	transactions   int
	lockedVersions []int64
	captureLocks   []int
}

func newProjectAnalysisFixture(ids ...int64) *projectAnalysisFixture {
	f := &projectAnalysisFixture{independentAnalysisFixture: &independentAnalysisFixture{workflowFixture: &workflowFixture{}},
		states: map[int64]editing.PageState{}, lines: map[int64][]editing.Source{}}
	for i, id := range ids {
		state := admittedPage()
		state.Page.ID, state.Page.Kind, state.Page.OrderKey = id, "image", int64(i)
		state.Page.AssetID = new(int64(7))
		f.pages = append(f.pages, state.Page)
		f.states[state.Page.ID] = state
	}
	return f
}
func (f *projectAnalysisFixture) Within(ctx context.Context, run func(Writer) error) error {
	f.transactions++
	return run(f)
}
func (f *projectAnalysisFixture) Pages(context.Context, int64, *int64) ([]editing.Page, error) {
	return f.pages, nil
}
func (f *projectAnalysisFixture) LockPage(_ context.Context, id int64) (editing.PageState, error) {
	f.lockedVersions = append(f.lockedVersions, id)
	return f.states[id], nil
}
func (f *projectAnalysisFixture) LiveSources(_ context.Context, id int64) ([]editing.Source, error) {
	f.captureLocks = append(f.captureLocks, len(f.lockedVersions))
	return f.lines[id], nil
}
func (f *projectAnalysisFixture) Admit(_ context.Context, admission tasks.Admission) (int64, []tasks.Metadata, error) {
	if f.groupError != nil {
		return 0, nil, f.groupError
	}
	f.groups = append(f.groups, admission)
	receipts := make([]tasks.Metadata, 0, len(admission.Drafts))
	for _, draft := range admission.Drafts {
		metadata := tasks.Base{ID: int64(100 + len(f.created)), Kind: admission.Kind,
			ProjectID: draft.ProjectID, InitiatedBy: admission.ActorID, RetryCount: admission.RetryCount, Status: "queued"}
		f.created = append(f.created, AnalysisTask{Base: metadata, PageID: draft.PageID})
		receipts = append(receipts, metadata)
	}
	return 1, receipts, nil
}
func (f *projectAnalysisFixture) EnqueueTaskBatch(_ context.Context, ids []int64) error {
	f.batches = append(f.batches, append([]int64{}, ids...))
	return nil
}
func projectAnalysisService(t *testing.T, f *projectAnalysisFixture) *Service {
	t.Helper()
	s, err := NewService(f, f, f, nil)
	if err != nil {
		t.Fatal(err)
	}
	return s
}
func TestProjectAnalysisChecksEmptyPagesAfterLockingWithoutFreezingContent(t *testing.T) {
	f := newProjectAnalysisFixture(3, 1, 5, 6, 7, 8)
	state := f.states[5]
	state.Page.AssetID = nil
	f.states[5] = state
	f.pages[4].Kind = "text"
	state = f.states[8]
	state.Page.AssetID = nil
	f.states[8] = state
	s := projectAnalysisService(t, f)
	admission := Admission{Actor: biz.Actor{ID: 9}, CanEditSource: true}
	ids, err := s.AnalyzeProject(context.Background(), admission, 2)
	if err != nil || !reflect.DeepEqual(ids, []int64{100, 101, 102}) || len(f.batches) != 1 || !reflect.DeepEqual(f.batches[0], ids) || f.taskJobs != 0 {
		t.Fatalf("ordered batch not admitted once: ids=%v batches=%v singlejobs=%d err=%v", ids, f.batches, f.taskJobs, err)
	}
	if !reflect.DeepEqual(f.lockedVersions, []int64{1, 3, 5, 6, 7, 8}) || !reflect.DeepEqual(f.captureLocks, []int{6, 6, 6}) {
		t.Fatalf("admission must check empty-page eligibility after locking: locks=%v reads=%v", f.lockedVersions, f.captureLocks)
	}
	first, second := f.created[0], f.created[1]
	if first.PageID != 3 || second.PageID != 1 || second.Status != "queued" {
		t.Fatalf("wrong page identity: %+v %+v", first, second)
	}
	// A new submission looks at current pages rather than replaying old work.
	f.pages, f.states = nil, nil
	replayed, err := s.AnalyzeProject(context.Background(), admission, 2)
	if err != nil || len(replayed) != 0 || len(f.batches) != 1 || len(f.created) != 3 {
		t.Fatalf("empty new submission reused or enqueued old work: %v %v", replayed, err)
	}
}

func TestProjectAnalysisSkipsEveryPageWithExistingEntries(t *testing.T) {
	f := newProjectAnalysisFixture(3, 1, 5, 6)
	f.lines[1] = []editing.Source{{ID: 11, Raw: ""}}
	f.lines[5] = []editing.Source{{ID: 12, Raw: "existing original"}}
	f.lines[6] = []editing.Source{{ID: 13, Raw: "", X: new(0.5), Y: new(0.5), Translation: &editing.Translation{Content: "translation"}, Proof: &editing.Proof{Content: "proof"}}}
	service := projectAnalysisService(t, f)
	admission := Admission{Actor: biz.Actor{ID: 9}, CanEditSource: true}
	ids, err := service.AnalyzeProject(context.Background(), admission, 2)
	if err != nil || len(ids) != 1 || len(f.created) != 1 || f.created[0].PageID != 3 || len(f.groups) != 1 || len(f.groups[0].Drafts) != 1 {
		t.Fatal("nonempty pages were admitted or blocked the empty page", ids, f.created, err)
	}
	f.lines[3] = []editing.Source{{ID: 14, Requirement: "separator"}}
	ids, err = service.AnalyzeProject(context.Background(), admission, 2)
	if err != nil || len(ids) != 0 || len(f.groups) != 1 || len(f.batches) != 1 {
		t.Fatal("all-nonempty batch created work", ids, f.groups, err)
	}
}
func TestProjectAnalysisRejectsUnauthorizedInvalidAndOversizedBatches(t *testing.T) {
	for _, row := range []struct {
		name   string
		can    bool
		pages  int
		code   biz.Code
		reason string
	}{
		{"reader", false, 1, biz.CodeForbidden, ""},
		{"too-many-pages", true, biz.MaxProjectPages + 1, biz.CodeInvalid, biz.ReasonProjectPageLimitExceeded},
	} {
		t.Run(row.name, func(t *testing.T) {
			f := newProjectAnalysisFixture()
			f.pages = make([]editing.Page, row.pages)
			_, err := projectAnalysisService(t, f).AnalyzeProject(context.Background(), Admission{Actor: biz.Actor{ID: 9}, CanEditSource: row.can}, 2)
			var failure *biz.Error
			if !errors.As(err, &failure) || failure.Code != row.code || failure.Reason != row.reason || len(f.created) != 0 || len(f.batches) != 0 {
				t.Fatal("invalid batch admitted", err)
			}
			if row.code == biz.CodeForbidden && f.transactions != 0 {
				t.Fatal("unauthorized batch entered a write transaction")
			}
		})
	}
}
