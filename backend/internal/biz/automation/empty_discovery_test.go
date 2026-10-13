package automation

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/delivery"
	"poncis/backend/internal/biz/editing"
)

type independentAnalysisFixture struct {
	*workflowFixture
	PageAnalyzer
	delivery.ObjectStore
}

func (f *independentAnalysisFixture) Within(ctx context.Context, _ int64, run func(Writer) error) error {
	return run(f)
}
func (f *independentAnalysisFixture) File(context.Context, int64) (editing.File, error) {
	return f.page.File, nil
}
func (*independentAnalysisFixture) SourceLanguage(context.Context, int64) (string, error) {
	return "ja", nil
}
func (f *independentAnalysisFixture) CreateAnalysis(_ context.Context, projectID, fileID, actorID int64, args AnalyzeArguments, snapshot AnalysisSnapshot, skipped int) (AnalysisTask, error) {
	f.analysis = AnalysisTask{ID: 31, ProjectID: projectID, FileID: fileID, InitiatedBy: actorID, Arguments: args, Snapshot: snapshot, SkippedCount: skipped, Status: "queued"}
	return f.analysis, nil
}
func (f *independentAnalysisFixture) Analysis(context.Context, int64) (AnalysisTask, error) {
	return f.analysis, nil
}

func TestIndependentAnalysisCanCorrectAnEmptyDiscovery(t *testing.T) {
	fixture := &independentAnalysisFixture{workflowFixture: &workflowFixture{page: admittedPage(), emptyDiscovery: true}}
	fixture.page.File.Kind = "image"
	fixture.page.Version.AssetID = new(int64(7))
	service, err := NewService(fixture, fixture, fixture, nil)
	if err != nil {
		t.Fatal(err)
	}
	call, err := service.Analyze(context.Background(), Admission{Actor: biz.Actor{ID: 9}, CanEditSource: true}, 1, "correct-empty", AnalyzeArguments{
		FileVersionID: 4, SourceSetVersion: 2, Mode: "both",
	})
	if err != nil || call.Status != "queued" || !call.Snapshot.InitialPage || fixture.analysisJobs != 1 || fixture.emptyDiscoveryChecks != 0 {
		t.Fatal("independent recognition was suppressed by a cached empty page", call, err)
	}
}

// The fake retains the same operation receipt while the live chapter can change between replays.
type projectAnalysisFixture struct {
	*independentAnalysisFixture
	pages          []editing.File
	states         map[int64]editing.PageState
	lines          map[int64][]editing.Source
	created        []AnalysisTask
	batches        [][]int64
	receipts       map[string][]int64
	captures       int
	transactions   int
	lockedVersions []int64
	captureLocks   []int
}

func newProjectAnalysisFixture(ids ...int64) *projectAnalysisFixture {
	f := &projectAnalysisFixture{independentAnalysisFixture: &independentAnalysisFixture{workflowFixture: &workflowFixture{}},
		states: map[int64]editing.PageState{}, lines: map[int64][]editing.Source{}, receipts: map[string][]int64{}}
	for i, id := range ids {
		state := admittedPage()
		state.File.ID, state.File.Kind, state.File.OrderKey = id, "image", int64(i)
		state.Version.ID, state.Version.FileID = id+10, id
		state.File.ActiveVersionID, state.Version.AssetID = new(state.Version.ID), new(int64(7))
		f.pages = append(f.pages, state.File)
		f.states[state.Version.ID] = state
	}
	return f
}
func (f *projectAnalysisFixture) Within(ctx context.Context, _ int64, run func(Writer) error) error {
	f.transactions++
	return run(f)
}
func (f *projectAnalysisFixture) Pages(context.Context, int64, *int64) ([]editing.File, error) {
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
func (f *projectAnalysisFixture) Operation(_ context.Context, _, _ int64, kind, key string, _ any, run func() ([]int64, error)) ([]int64, error) {
	if ids, ok := f.receipts[kind+key]; ok {
		return ids, nil
	}
	f.captures++
	ids, err := run()
	if err == nil {
		f.receipts[kind+key] = append([]int64{}, ids...)
	}
	return ids, err
}
func (f *projectAnalysisFixture) CreateAnalysis(_ context.Context, projectID, fileID, actorID int64, args AnalyzeArguments, snapshot AnalysisSnapshot, skipped int) (AnalysisTask, error) {
	call := AnalysisTask{ID: int64(100 + len(f.created)), ProjectID: projectID, FileID: fileID, FileVersionID: args.FileVersionID,
		InitiatedBy: actorID, Arguments: args, Snapshot: snapshot, SkippedCount: skipped, Status: "queued"}
	f.created = append(f.created, call)
	return call, nil
}
func (f *projectAnalysisFixture) FinishAnalysis(_ context.Context, call AnalysisTask, _, _ int, _ map[string]int64) error {
	for i := range f.created {
		if f.created[i].ID == call.ID {
			f.created[i].Status = "succeeded"
		}
	}
	return nil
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
func TestProjectAnalysisCapturesOrderedEligiblePagesOnceAndPreservesManualContent(t *testing.T) {
	f := newProjectAnalysisFixture(3, 1, 5, 6, 7, 8)
	// The repository supplies canonical order, independent of numeric ID or filename.
	f.lines[11] = []editing.Source{{ID: 60, Content: "human original", X: new(0.2), Y: new(0.3), PositionType: new("inside"), Requirement: "required", Version: 4}}
	state := f.states[15]
	state.Version.AssetID = nil
	f.states[15] = state
	state = f.states[16]
	state.Version.NoText = true
	f.states[16] = state
	f.pages[4].Kind = "text"
	f.pages[5].ActiveVersionID = nil
	s := projectAnalysisService(t, f)
	admission := Admission{Actor: biz.Actor{ID: 9}, CanEditSource: true}
	ids, err := s.AnalyzeProject(context.Background(), admission, 2, "batch", AnalyzeProjectArguments{Mode: "both"})
	if err != nil || !reflect.DeepEqual(ids, []int64{100, 101}) || len(f.batches) != 1 || !reflect.DeepEqual(f.batches[0], ids) || f.analysisJobs != 0 {
		t.Fatalf("ordered batch not captured once: ids=%v batches=%v singlejobs=%d err=%v", ids, f.batches, f.analysisJobs, err)
	}
	if !reflect.DeepEqual(f.lockedVersions, []int64{11, 13, 15, 16, 17}) || !reflect.DeepEqual(f.captureLocks, []int{5, 5}) {
		t.Fatalf("page locks must precede source capture in numeric resource order: locks=%v capture=%v", f.lockedVersions, f.captureLocks)
	}
	first, human := f.created[0], f.created[1]
	if first.FileID != 3 || first.FileVersionID != 13 || first.Arguments.SourceSetVersion != 2 || !first.Snapshot.InitialPage ||
		human.FileID != 1 || human.Status != "succeeded" || human.Arguments.Overwrite || human.Snapshot.Sources[0].Content != "human original" {
		t.Fatalf("wrong page/version or manual-content policy: %+v %+v", first, human)
	}
	// A replay uses its persisted identifiers even after every live page disappeared.
	f.pages, f.states = nil, nil
	replayed, err := s.AnalyzeProject(context.Background(), admission, 2, "batch", AnalyzeProjectArguments{Mode: "both"})
	if err != nil || !reflect.DeepEqual(replayed, ids) || len(f.batches) != 1 || len(f.created) != 2 || f.captures != 1 {
		t.Fatalf("replay recaptured or enqueued paid work: %v %v", replayed, err)
	}
}
func TestProjectAnalysisDoesNotQueueCompletedOrIneligiblePages(t *testing.T) {
	for _, mode := range []string{"text", "markers"} {
		t.Run(mode, func(t *testing.T) {
			f := newProjectAnalysisFixture(1)
			if mode == "text" {
				f.lines[11] = []editing.Source{{ID: 6, Content: "manual", Requirement: "required"}}
			}
			ids, err := projectAnalysisService(t, f).AnalyzeProject(context.Background(), Admission{Actor: biz.Actor{ID: 9}, CanEditSource: true}, 2, mode, AnalyzeProjectArguments{Mode: mode})
			if err != nil || len(ids) != 1 || len(f.batches) != 0 || f.created[0].Status != "succeeded" {
				t.Fatal(ids, f.batches, f.created, err)
			}
		})
	}
	f := newProjectAnalysisFixture(1)
	f.pages[0].Kind = "text"
	ids, err := projectAnalysisService(t, f).AnalyzeProject(context.Background(), Admission{Actor: biz.Actor{ID: 9}, CanEditSource: true}, 2, "no-images", AnalyzeProjectArguments{Mode: "both"})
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
		{"reader", "both", false, 1, biz.CodeForbidden, ""},
		{"bad-mode", "other", true, 1, biz.CodeInvalid, ""},
		{"too-many-pages", "both", true, 5001, biz.CodeInvalid, biz.ReasonProjectPageLimitExceeded},
	} {
		t.Run(row.name, func(t *testing.T) {
			f := newProjectAnalysisFixture()
			f.pages = make([]editing.File, row.pages)
			_, err := projectAnalysisService(t, f).AnalyzeProject(context.Background(), Admission{Actor: biz.Actor{ID: 9}, CanEditSource: row.can}, 2, row.name, AnalyzeProjectArguments{Mode: row.mode})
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
