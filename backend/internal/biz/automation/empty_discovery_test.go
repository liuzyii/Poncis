package automation

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/delivery"
	"poncis/backend/internal/biz/editing"
	"poncis/backend/internal/biz/tasks"
)

type independentAnalysisFixture struct {
	*workflowFixture
	PageAnalyzer
	delivery.ObjectStore
}

func (f *independentAnalysisFixture) Within(ctx context.Context, _ int64, run func(Writer) error) error {
	return run(f)
}
func (f *independentAnalysisFixture) Page(context.Context, int64) (editing.Page, error) {
	return f.page.Page, nil
}
func (*independentAnalysisFixture) SourceLanguage(context.Context, int64) (string, error) {
	return "ja", nil
}
func (f *independentAnalysisFixture) CreateAnalysis(_ context.Context, projectID, fileID, actorID int64, retryCount int) (AnalysisTask, error) {
	f.analysis = AnalysisTask{Base: tasks.Base{ID: 31, ProjectID: projectID, InitiatedBy: actorID, RetryCount: retryCount, Status: "queued"},
		PageID: fileID}
	return f.analysis, nil
}
func (f *independentAnalysisFixture) Analysis(context.Context, int64) (AnalysisTask, error) {
	value := f.analysis
	// The real repository derives mode and scope from the admitting group.
	for i := len(f.groups) - 1; i >= 0; i-- {
		for _, target := range f.groups[i].Targets {
			if target.TaskID == value.ID {
				value.Mode, value.Scope = f.groups[i].Mode, f.groups[i].Scope
				return value, nil
			}
		}
	}
	return value, nil
}

func TestIndependentAnalysisAdmitsWithoutAnEmptyDiscoveryCache(t *testing.T) {
	fixture := &independentAnalysisFixture{workflowFixture: &workflowFixture{page: admittedPage()}}
	fixture.page.Page.Kind = "image"
	fixture.page.Page.AssetID = new(int64(7))
	service, err := NewService(fixture, fixture, fixture, nil)
	if err != nil {
		t.Fatal(err)
	}
	call, err := service.Analyze(context.Background(), Admission{Actor: biz.Actor{ID: 9}, CanEditSource: true}, 1, AnalyzeArguments{
		PageID: 1,
	})
	if err != nil || call.Status != "queued" || fixture.groups[0].Mode != "text" || fixture.analysisJobs != 1 {
		t.Fatal("independent recognition was suppressed or captured at admission", call, err)
	}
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
func (f *projectAnalysisFixture) Within(ctx context.Context, _ int64, run func(Writer) error) error {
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
func (f *projectAnalysisFixture) CreateAnalysis(_ context.Context, projectID, fileID, actorID int64, retryCount int) (AnalysisTask, error) {
	call := AnalysisTask{Base: tasks.Base{ID: int64(100 + len(f.created)), ProjectID: projectID, InitiatedBy: actorID, RetryCount: retryCount, Status: "queued"},
		PageID: fileID}
	f.created = append(f.created, call)
	return call, nil
}
func (f *projectAnalysisFixture) EnqueueAnalysisBatch(_ context.Context, ids []int64) error {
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
func TestProjectAnalysisAdmitsOrderedEligiblePagesOnceWithoutCapturingContent(t *testing.T) {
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
	ids, err := s.AnalyzeProject(context.Background(), admission, 2, AnalyzeProjectArguments{Mode: "text"})
	if err != nil || !reflect.DeepEqual(ids, []int64{100, 101, 102}) || len(f.batches) != 1 || !reflect.DeepEqual(f.batches[0], ids) || f.analysisJobs != 0 {
		t.Fatalf("ordered batch not admitted once: ids=%v batches=%v singlejobs=%d err=%v", ids, f.batches, f.analysisJobs, err)
	}
	if !reflect.DeepEqual(f.lockedVersions, []int64{1, 3, 5, 6, 7, 8}) || len(f.captureLocks) != 0 {
		t.Fatalf("admission must lock pages for validation without capturing content: locks=%v capture=%v", f.lockedVersions, f.captureLocks)
	}
	first, second := f.created[0], f.created[1]
	if first.PageID != 3 || f.groups[0].Mode != "text" || second.PageID != 1 || second.Status != "queued" {
		t.Fatalf("wrong page identity or mode: %+v %+v", first, second)
	}
	// A new submission looks at current pages rather than replaying old work.
	f.pages, f.states = nil, nil
	replayed, err := s.AnalyzeProject(context.Background(), admission, 2, AnalyzeProjectArguments{Mode: "text"})
	if err != nil || len(replayed) != 0 || len(f.batches) != 1 || len(f.created) != 3 {
		t.Fatalf("empty new submission reused or enqueued old work: %v %v", replayed, err)
	}
}
func TestProjectAnalysisDoesNotSkipFilledOriginals(t *testing.T) {
	for _, mode := range []string{"", "text"} {
		t.Run(mode, func(t *testing.T) {
			f := newProjectAnalysisFixture(1)
			ids, err := projectAnalysisService(t, f).AnalyzeProject(context.Background(), Admission{Actor: biz.Actor{ID: 9}, CanEditSource: true}, 2, AnalyzeProjectArguments{Mode: mode})
			if err != nil || len(ids) != 1 || len(f.batches) != 1 || f.created[0].Status != "queued" {
				t.Fatal(ids, f.batches, f.created, err)
			}
		})
	}
	f := newProjectAnalysisFixture(1)
	f.pages[0].Kind = "text"
	ids, err := projectAnalysisService(t, f).AnalyzeProject(context.Background(), Admission{Actor: biz.Actor{ID: 9}, CanEditSource: true}, 2, AnalyzeProjectArguments{Mode: "text"})
	if err != nil || len(ids) != 0 || len(f.batches) != 0 {
		t.Fatal(ids, f.batches, err)
	}
}
func TestProjectAnalysisRejectsUnauthorizedInvalidAndOversizedBatches(t *testing.T) {
	for _, row := range []struct {
		name, mode string
		can        bool
		pages      int
		code       biz.Code
		reason     string
	}{
		{"reader", "text", false, 1, biz.CodeForbidden, ""},
		{"bad-mode", "other", true, 1, biz.CodeInvalid, ""},
		{"too-many-pages", "text", true, 5001, biz.CodeInvalid, biz.ReasonProjectPageLimitExceeded},
	} {
		t.Run(row.name, func(t *testing.T) {
			f := newProjectAnalysisFixture()
			f.pages = make([]editing.Page, row.pages)
			_, err := projectAnalysisService(t, f).AnalyzeProject(context.Background(), Admission{Actor: biz.Actor{ID: 9}, CanEditSource: row.can}, 2, AnalyzeProjectArguments{Mode: row.mode})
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
