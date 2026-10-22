package automation

import (
	"context"
	"errors"
	"maps"
	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/tasks"
	"reflect"
	"slices"
	"testing"
	"time"
)

// One fixture exercises frozen task input without any live extraction cache or session lease.
// No model, database or editing command outside this fixture is contacted.
type termTasksFixture struct {
	TermTaskWriter
	children    []TermTask
	groups      map[int64]TermTaskGroup
	nextGroup   int64
	input       map[int64]TermExtractionInput
	inputErrors map[int64]error
	archived    map[int64]bool
	commitError error
	next        int64
	queued      int
	paid        []TermExtractionInput
	model       func(TermExtractionInput) ([]ProposedTerm, error)
}

func newTermTasksFixture(t *testing.T) (*termTasksFixture, *TermTaskService) {
	t.Helper()
	f := &termTasksFixture{input: map[int64]TermExtractionInput{}, groups: map[int64]TermTaskGroup{}, next: 20, nextGroup: 14}
	for id, source := range map[int64]string{2: "Tokyo", 6: "Osaka", 7: "Kyoto"} {
		f.input[id] = TermExtractionInput{ProjectID: id, SourceLanguage: "ja", TargetLanguage: "zh-CN",
			Pairs: []TermPair{{Source: source}}, Existing: TermBankSnapshot{BaseID: 5}}
	}
	service, err := NewTermTaskService(f, extractionModel(func(_ context.Context, input TermExtractionInput) ([]ProposedTerm, ModelMetadata, error) {
		f.paid = append(f.paid, input)
		if f.model != nil {
			values, err := f.model(input)
			return values, ModelMetadata{}, err
		}
		return []ProposedTerm{{Source: input.Pairs[0].Source, Type: 999}}, ModelMetadata{}, nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	return f, service
}

func (f *termTasksFixture) Within(ctx context.Context, run func(TermTaskWriter) error) error {
	children, groups, queued := slices.Clone(f.children), maps.Clone(f.groups), f.queued
	err := run(f)
	if err == nil && f.commitError != nil {
		err, f.commitError = f.commitError, nil
	}
	if err != nil {
		f.children, f.groups, f.queued = children, groups, queued
	}
	return err
}
func (f *termTasksFixture) Execution(ctx context.Context, _ int64, run func(TermTaskRepository) error) error {
	return run(f)
}
func (f *termTasksFixture) Task(_ context.Context, id int64) (TermTask, error) {
	for _, child := range f.children {
		if child.ID == id {
			return child, nil
		}
	}
	return TermTask{}, &biz.Error{Code: biz.CodeNotFound}
}
func (f *termTasksFixture) Group(_ context.Context, id int64) (TermTaskGroup, []TermTask, error) {
	group, ok := f.groups[id]
	if !ok {
		return TermTaskGroup{}, nil, &biz.Error{Code: biz.CodeNotFound}
	}
	children := []TermTask{}
	for _, child := range f.children {
		if child.GroupID == id {
			children = append(children, child)
		}
	}
	return group, children, nil
}
func (f *termTasksFixture) LanguagePair(_ context.Context, projectID int64) (LanguagePair, error) {
	return LanguagePair{ProjectID: projectID, ProjectSetID: 8, Source: "ja", Target: "zh-CN"}, nil
}
func (f *termTasksFixture) LockProject(_ context.Context, projectID int64) (bool, error) {
	return f.archived[projectID], nil
}
func (f *termTasksFixture) TermInput(_ context.Context, projectID int64) (TermExtractionInput, error) {
	return f.input[projectID], f.inputErrors[projectID]
}
func (f *termTasksFixture) Admit(_ context.Context, admission tasks.Admission) (int64, []tasks.Metadata, error) {
	if err := admission.Validate(); err != nil {
		return 0, nil, err
	}
	f.nextGroup++
	id := f.nextGroup
	f.groups[id] = TermTaskGroup{ID: id, ProjectSetID: admission.ProjectSetID, InitiatedBy: admission.ActorID, Scope: admission.Scope}
	receipts := make([]tasks.Metadata, 0, len(admission.Drafts))
	for ordinal, draft := range admission.Drafts {
		f.next++
		status := tasks.StatusQueued
		if draft.SkipReason != "" {
			status = tasks.StatusSucceeded
		}
		metadata := tasks.Base{ID: f.next, Kind: tasks.KindTerms, ProjectID: draft.ProjectID,
			InitiatedBy: admission.ActorID, RetryCount: admission.RetryCount, Status: status}
		f.children = append(f.children, TermTask{Base: metadata, GroupID: id, Ordinal: ordinal, SkippedReason: draft.SkipReason})
		receipts = append(receipts, metadata)
	}
	return id, receipts, nil
}
func (f *termTasksFixture) LockGroup(_ context.Context, id int64) (TermTaskGroup, error) {
	return f.groups[id], nil
}
func (f *termTasksFixture) LockTermTask(ctx context.Context, id int64) (TermTask, error) {
	return f.Task(ctx, id)
}
func (f *termTasksFixture) put(value TermTask) {
	for index := range f.children {
		if f.children[index].ID == value.ID {
			f.children[index] = value
			return
		}
	}
}
func (f *termTasksFixture) ClaimTermTask(_ context.Context, value TermTask) (TermTask, error) {
	value.Status = "running"
	f.put(value)
	return value, nil
}
func (f *termTasksFixture) FinishTermTask(ctx context.Context, value TermTask, result *TermExtractionResult, failure string) (bool, error) {
	current, _ := f.Task(ctx, value.ID)
	// The execution session lock and the running condition fence a late response; no attempt token.
	if f.groups[value.GroupID].Cancelled || current.Status != "running" {
		return false, nil
	}
	current.Result = result
	current.Status = "succeeded"
	if failure != "" {
		if result != nil {
			// A stable skip decision is not a paid failure.
			current.SkippedReason = failure
		} else {
			current.Status = "failed"
		}
	}
	f.put(current)
	return true, nil
}
func (f *termTasksFixture) QueueTermGroup(context.Context, int64) error {
	f.queued++
	return nil
}
func (f *termTasksFixture) CancelTermTask(_ context.Context, value TermTask) (TermTask, error) {
	value.Status = "cancelled"
	f.put(value)
	return value, nil
}
func (f *termTasksFixture) FailTermGroup(_ context.Context, id int64) error {
	for index, child := range f.children {
		if child.GroupID == id && (child.Status == "queued" || child.Status == "running") {
			child.Status = "failed"
			f.children[index] = child
		}
	}
	return nil
}
func TestTermTaskIndependentAdmissionAndEmptyPolicy(t *testing.T) {
	f, service := newTermTasksFixture(t)
	actor := biz.Actor{ID: 9}
	f.input[6] = TermExtractionInput{ProjectID: 6}
	if _, err := service.Start(context.Background(), actor, 8, []TermTaskProject{{ID: 6}}); err == nil || len(f.children) != 0 {
		t.Fatal("single empty chapter created a job", err, f.children)
	}
	projects := []TermTaskProject{{ID: 6, SkipEmpty: true}, {ID: 2, SkipEmpty: true}}
	id, err := service.Start(context.Background(), actor, 8, projects)
	if err != nil || id != 15 || len(f.children) != 2 || f.children[0].Status != "succeeded" || f.children[0].SkippedReason != biz.ReasonNoSavedOriginalText || f.queued != 1 || len(f.paid) != 0 {
		t.Fatal("all admission lost its empty explanation or atomic queue", err, f)
	}
	if again, err := service.Start(context.Background(), actor, 8, projects); err != nil || again == id || f.queued != 2 || len(f.children) != 4 {
		t.Fatal("separate submission reused work", again, err, f)
	}
	if _, err = service.Start(context.Background(), actor, 8, projects); err != nil || len(f.children) != 6 {
		t.Fatal("separate submission reused work", err)
	}
	service.extractor = nil
	if _, err = service.Start(context.Background(), actor, 8, projects); err == nil || len(f.children) != 6 {
		t.Fatal("missing model created queued work", err)
	}
}

func TestTermTaskArchivedChapterRejectsWorkUntilReopened(t *testing.T) {
	f, service := newTermTasksFixture(t)
	f.archived = map[int64]bool{2: true}
	actor := biz.Actor{ID: 9}
	_, err := service.Start(context.Background(), actor, 8, []TermTaskProject{{ID: 2}})
	var failure *biz.Error
	if !errors.As(err, &failure) || failure.Code != biz.CodeConflict || len(f.children) != 0 || f.queued != 0 {
		t.Fatal("archived chapter admitted terminology work", f.children, err)
	}
	f.archived[2] = false
	groupID, err := service.Start(context.Background(), actor, 8, []TermTaskProject{{ID: 2}, {ID: 6}})
	if err != nil {
		t.Fatal(err)
	}
	f.archived[2] = true
	if err := service.Run(context.Background(), groupID); err != nil || len(f.paid) != 1 || f.paid[0].ProjectID != 6 ||
		f.children[0].Status != tasks.StatusFailed || f.children[1].Status != tasks.StatusSucceeded {
		t.Fatal("archived chapter reached the model or stopped another chapter", f.children, f.paid, err)
	}
	f.archived[2] = false
	retried, err := service.Change(context.Background(), actor, f.children[0].ID, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := service.Run(context.Background(), retried.GroupID); err != nil || len(f.paid) != 2 || f.paid[1].ProjectID != 2 ||
		f.children[2].Status != tasks.StatusSucceeded || f.children[0].Status != tasks.StatusFailed {
		t.Fatal("reopened chapter did not complete its independent retry", f.children, f.paid, err)
	}
}

func TestTermTaskInterruptedDeliveryFailsWithoutAnotherPaidCall(t *testing.T) {
	f, service := newTermTasksFixture(t)
	groupID, err := service.Start(context.Background(), biz.Actor{ID: 9}, 8, []TermTaskProject{{ID: 2}})
	if err != nil {
		t.Fatal(err)
	}
	f.children[0].Status = "running"
	if err = service.Run(context.Background(), groupID); err != nil {
		t.Fatal(err)
	}
	if len(f.children) != 1 || f.children[0].Status != "failed" || f.children[0].RetryCount != 0 || len(f.paid) != 0 {
		t.Fatal("interrupted work silently created or paid for another attempt", f.children)
	}
	if err = service.Run(context.Background(), groupID); err != nil || len(f.children) != 1 || len(f.paid) != 0 {
		t.Fatal("queue redelivery retried terminal work", err, f.children)
	}
}

func TestTermTaskExecutionReadsCurrentDataAndContinuesPaidFailure(t *testing.T) {
	f, service := newTermTasksFixture(t)
	_, err := service.Start(context.Background(), biz.Actor{ID: 9}, 8, []TermTaskProject{{ID: 2}, {ID: 6}, {ID: 7}})
	if err != nil {
		t.Fatal(err)
	}
	f.model = func(input TermExtractionInput) ([]ProposedTerm, error) {
		if input.ProjectID == 2 {
			return []ProposedTerm{{Source: "Tokyo", Target: "东京", Type: 999}}, nil
		}
		if len(input.ContextTerms) != 1 || input.ContextTerms[0].Source != "Tokyo" {
			t.Fatal("later chapters must reuse this group's earlier successes", input.ContextTerms)
		}
		if input.ProjectID == 6 {
			return nil, errors.New("model failed")
		}
		return []ProposedTerm{{Source: "Kyoto", Target: "京都", Type: 999}}, nil
	}
	if err = service.Run(context.Background(), 15); err != nil || len(f.paid) != 3 || f.children[0].Status != "succeeded" || f.children[1].Status != "failed" || f.children[2].Status != "succeeded" {
		t.Fatal("a paid failure stopped later chapters or lost completion", err, f)
	}
	if err = service.Run(context.Background(), 15); err != nil || len(f.paid) != 3 {
		t.Fatal("recovery repaid terminal chapters", err, len(f.paid))
	}
}

func TestTermTaskCancelRequiresRunningAndFencesLateResponse(t *testing.T) {
	f, service := newTermTasksFixture(t)
	groupID, err := service.Start(context.Background(), biz.Actor{ID: 9}, 8, []TermTaskProject{{ID: 2}, {ID: 6}, {ID: 7}})
	if err != nil {
		t.Fatal(err)
	}
	f.children[0].Status, f.children[0].Result = "succeeded", &TermExtractionResult{Proposals: []ProposedTerm{{Source: "Tokyo", Type: 999}}}
	if _, err = service.Change(context.Background(), biz.Actor{ID: 9}, f.children[2].ID, false); err == nil || f.children[2].Status != "queued" {
		t.Fatal("queued work was cancelled instead of deleted", err)
	}
	f.model = func(input TermExtractionInput) ([]ProposedTerm, error) {
		if input.ProjectID == 6 {
			if _, err := service.Change(context.Background(), biz.Actor{ID: 9}, f.children[1].ID, false); err != nil {
				t.Fatal(err)
			}
		}
		return []ProposedTerm{{Source: input.Pairs[0].Source, Type: 999}}, nil
	}
	if err = service.Run(context.Background(), groupID); err != nil || len(f.paid) != 2 || f.children[0].Status != "succeeded" || f.children[1].Status != "cancelled" || f.children[1].Result != nil || f.children[2].Status != "succeeded" {
		t.Fatal("single cancellation erased completed results, accepted a late response or stopped another chapter", err, f.children)
	}
}

func TestTermTaskCancelledLateAnswerNeverBecomesDedupContext(t *testing.T) {
	f, service := newTermTasksFixture(t)
	groupID, err := service.Start(context.Background(), biz.Actor{ID: 9}, 8, []TermTaskProject{{ID: 2}, {ID: 6}})
	if err != nil {
		t.Fatal(err)
	}
	f.model = func(input TermExtractionInput) ([]ProposedTerm, error) {
		if input.ProjectID == 2 {
			// The user cancels this running page while its model call is already in flight.
			if _, err := service.Change(context.Background(), biz.Actor{ID: 9}, f.children[0].ID, false); err != nil {
				t.Fatal(err)
			}
		} else if len(input.ContextTerms) != 0 {
			t.Fatal("cancelled page proposals leaked into the next chapter context")
		}
		return []ProposedTerm{{Source: input.Pairs[0].Source, Target: "译名", Type: 999}}, nil
	}
	if err = service.Run(context.Background(), groupID); err != nil || f.children[0].Status != "cancelled" || f.children[0].Result != nil || f.children[1].Status != "succeeded" || len(f.paid) != 2 {
		t.Fatal("cancelled late answer changed the receipt or stopped the next chapter", err, f.children)
	}
}

func TestTermTaskCancelledGroupDoesNotStartLaterModels(t *testing.T) {
	f, service := newTermTasksFixture(t)
	groupID, err := service.Start(context.Background(), biz.Actor{ID: 9}, 8, []TermTaskProject{{ID: 2}, {ID: 6}})
	if err != nil {
		t.Fatal(err)
	}
	f.model = func(input TermExtractionInput) ([]ProposedTerm, error) {
		// The next delivery sees the group cancelled and must not start another paid call.
		current := f.groups[groupID]
		current.Cancelled = true
		f.groups[groupID] = current
		return []ProposedTerm{{Source: input.Pairs[0].Source, Type: 999}}, nil
	}
	if err = service.Run(context.Background(), groupID); err != nil || len(f.paid) != 1 || f.children[1].Status != "queued" {
		t.Fatal("cancelled group kept calling models for later chapters", err, f.children, len(f.paid))
	}
}

func TestTermTaskFailureLogFollowsCommittedReceipt(t *testing.T) {
	logs := captureLogs(t)
	f, service := newTermTasksFixture(t)
	groupID, err := service.Start(context.Background(), biz.Actor{ID: 9}, 8, []TermTaskProject{{ID: 2}, {ID: 6}})
	if err != nil {
		t.Fatal(err)
	}
	f.model = func(input TermExtractionInput) ([]ProposedTerm, error) {
		if input.ProjectID == 2 {
			return nil, errors.New("synthetic model failure")
		}
		return []ProposedTerm{{Source: input.Pairs[0].Source, Target: "大阪", Type: 2}}, nil
	}
	if err = service.Run(context.Background(), groupID); err != nil {
		t.Fatal(err)
	}
	if f.children[0].Status != tasks.StatusFailed || f.children[1].Status != tasks.StatusSucceeded || len(f.paid) != 2 {
		t.Fatal("failed chapter prevented later work", f.children, len(f.paid))
	}
	if err = service.Run(context.Background(), groupID); err != nil {
		t.Fatal(err)
	}
	records := errorRecords(t, logs)
	if len(records) != 1 || records[0]["msg"] != "term extraction failed" || records[0]["task_id"] != float64(f.children[0].ID) || len(f.paid) != 2 {
		t.Fatal("committed failure was not logged exactly once", records, len(f.paid))
	}
}

func TestTermTaskCancelledLateFailureDoesNotLog(t *testing.T) {
	for _, wholeGroup := range []bool{false, true} {
		t.Run(map[bool]string{false: "chapter", true: "group"}[wholeGroup], func(t *testing.T) {
			logs := captureLogs(t)
			f, service := newTermTasksFixture(t)
			groupID, err := service.Start(context.Background(), biz.Actor{ID: 9}, 8, []TermTaskProject{{ID: 2}, {ID: 6}})
			if err != nil {
				t.Fatal(err)
			}
			f.model = func(input TermExtractionInput) ([]ProposedTerm, error) {
				if input.ProjectID != 2 {
					return []ProposedTerm{{Source: input.Pairs[0].Source, Target: "大阪", Type: 2}}, nil
				}
				if wholeGroup {
					group := f.groups[groupID]
					group.Cancelled = true
					f.groups[groupID] = group
					for index := range f.children {
						f.children[index].Status = tasks.StatusCancelled
					}
				} else if _, err := service.Change(context.Background(), biz.Actor{ID: 9}, f.children[0].ID, false); err != nil {
					t.Fatal(err)
				}
				return nil, errors.New("model failed after cancellation")
			}
			if err = service.Run(context.Background(), groupID); err != nil {
				t.Fatal(err)
			}
			wantStatus, wantCalls := tasks.StatusSucceeded, 2
			if wholeGroup {
				wantStatus, wantCalls = tasks.StatusCancelled, 1
			}
			if f.children[0].Status != tasks.StatusCancelled || f.children[1].Status != wantStatus || len(f.paid) != wantCalls {
				t.Fatal("late model failure changed cancellation or later chapter execution", f.children, len(f.paid))
			}
			if records := errorRecords(t, logs); len(records) != 0 {
				t.Fatal("cancelled model failure was logged as a committed failure", records)
			}
		})
	}
}

func TestTermTaskRolledBackFailureDoesNotLog(t *testing.T) {
	logs := captureLogs(t)
	f, service := newTermTasksFixture(t)
	groupID, err := service.Start(context.Background(), biz.Actor{ID: 9}, 8, []TermTaskProject{{ID: 2}})
	if err != nil {
		t.Fatal(err)
	}
	commitErr := &biz.Error{Code: biz.CodeNotFound, Message: "synthetic receipt resource missing"}
	f.model = func(TermExtractionInput) ([]ProposedTerm, error) {
		f.commitError = commitErr
		return nil, errors.New("synthetic model failure")
	}
	if err = service.Run(context.Background(), groupID); !errors.Is(err, commitErr) || f.children[0].Status != tasks.StatusRunning {
		t.Fatal("failed receipt commit did not preserve recoverable task", err, f.children)
	}
	if records := errorRecords(t, logs); len(records) != 0 {
		t.Fatal("rolled-back failure was logged", records)
	}
	if err = service.Run(context.Background(), groupID); err != nil || f.children[0].Status != tasks.StatusFailed || len(f.paid) != 1 {
		t.Fatal("interrupted receipt did not recover without another paid call", err, f.children, len(f.paid))
	}
	if records := errorRecords(t, logs); len(records) != 0 {
		t.Fatal("recovery emitted a duplicate model failure", records)
	}
}

func TestTermTaskRetryPreservesOriginalAndReadsCurrentData(t *testing.T) {
	f, service := newTermTasksFixture(t)
	_, err := service.Start(context.Background(), biz.Actor{ID: 9}, 8, []TermTaskProject{{ID: 2}})
	if err != nil {
		t.Fatal(err)
	}
	f.children[0].Status = "failed"
	original := f.children[0]
	if _, err := service.Change(context.Background(), biz.Actor{ID: 10}, original.ID, true); err == nil {
		t.Fatal("another member retried paid work")
	}
	f.input[2] = TermExtractionInput{ProjectID: 2, Pairs: []TermPair{{Source: "changed after admission"}}}
	successor, err := service.Change(context.Background(), biz.Actor{ID: 9}, original.ID, true)
	if err != nil || successor.ID == original.ID || successor.RetryCount != original.RetryCount+1 || successor.GroupID == original.GroupID || successor.Status != "queued" {
		t.Fatal("retry did not create an independent receipt without a stored snapshot", successor, err)
	}
	if !reflect.DeepEqual(f.children[0], original) || len(f.children) != 2 || f.queued != 2 {
		t.Fatal("retry mutated original or lost admission", f.children)
	}
	if again, err := service.Change(context.Background(), biz.Actor{ID: 9}, original.ID, true); err != nil || again.ID == successor.ID || len(f.children) != 3 || f.queued != 3 {
		t.Fatal("repeated retry did not create another independent task", again, err)
	}
	another, err := service.Change(context.Background(), biz.Actor{ID: 9}, original.ID, true)
	if err != nil || another.ID == successor.ID || another.GroupID == successor.GroupID || another.RetryCount != 1 || len(f.children) != 4 || f.queued != 4 {
		t.Fatal("a distinct retry command did not get an independent group", another, err)
	}
	if err = service.Run(context.Background(), successor.GroupID); err != nil || len(f.paid) != 1 || f.paid[0].Pairs[0].Source != "changed after admission" || f.children[1].Status != "succeeded" || f.children[1].Result == nil {
		t.Fatal("retry replayed admission input instead of reading current data", err, f.paid)
	}
	if _, err = service.Change(context.Background(), biz.Actor{ID: 9}, successor.ID, true); err == nil {
		t.Fatal("succeeded task retried")
	}
	f.children[3].Status = "failed"
	third, err := service.Change(context.Background(), biz.Actor{ID: 9}, another.ID, true)
	if err != nil || third.RetryCount != 2 || third.GroupID == another.GroupID {
		t.Fatal("retry count did not advance from the retried input", third, err)
	}
}

func TestTermGroupInputRejectionIsolatedToItsChapter(t *testing.T) {
	f, service := newTermTasksFixture(t)
	id, err := service.Start(context.Background(), biz.Actor{ID: 9}, 8, []TermTaskProject{{ID: 2}, {ID: 6}})
	if err != nil {
		t.Fatal(err)
	}
	f.inputErrors = map[int64]error{2: &biz.Error{Code: biz.CodeConflict, Message: "archived"}}
	if err = service.Run(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	if f.children[0].Status != "failed" || f.children[1].Status != "succeeded" || len(f.paid) != 1 || f.paid[0].ProjectID != 6 {
		t.Fatal(f.children, f.paid)
	}
}
func TestTermGroupDeletedChapterDoesNotStrandRemainingChapters(t *testing.T) {
	f, service := newTermTasksFixture(t)
	id, err := service.Start(context.Background(), biz.Actor{ID: 9}, 8, []TermTaskProject{{ID: 2}, {ID: 6}})
	if err != nil {
		t.Fatal(err)
	}
	f.model = func(input TermExtractionInput) ([]ProposedTerm, error) {
		if input.ProjectID == 2 {
			f.children = slices.DeleteFunc(f.children, func(child TermTask) bool { return child.ProjectID == 2 })
		}
		return []ProposedTerm{{Source: input.Pairs[0].Source, Type: 999}}, nil
	}
	if err = service.Run(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	if len(f.children) != 1 || f.children[0].ProjectID != 6 || f.children[0].Status != "succeeded" || len(f.paid) != 2 {
		t.Fatal(f.children, f.paid)
	}
}
func TestTermGroupInfrastructureFailureRemainsRetryable(t *testing.T) {
	f, service := newTermTasksFixture(t)
	id, err := service.Start(context.Background(), biz.Actor{ID: 9}, 8, []TermTaskProject{{ID: 2}, {ID: 6}})
	if err != nil {
		t.Fatal(err)
	}
	cause := errors.New("connection unavailable")
	f.inputErrors = map[int64]error{2: cause}
	if err = service.Run(context.Background(), id); !errors.Is(err, cause) {
		t.Fatal(err)
	}
	if f.children[0].Status != "queued" || f.children[1].Status != "queued" || len(f.paid) != 0 {
		t.Fatal(f.children, f.paid)
	}
	delete(f.groups, id)
	if err = service.Run(context.Background(), id); err != nil {
		t.Fatal("removed whole group still retried", err)
	}
}

func TestTermGroupProcessesAfterSkippedFirstChapter(t *testing.T) {
	for _, phase := range []string{"admission", "execution"} {
		t.Run(phase, func(t *testing.T) {
			f, service := newTermTasksFixture(t)
			if phase == "admission" {
				f.input[6] = TermExtractionInput{ProjectID: 6}
			}
			groupID, err := service.Start(context.Background(), biz.Actor{ID: 9}, 8,
				[]TermTaskProject{{ID: 6, SkipEmpty: true}, {ID: 2, SkipEmpty: true}})
			if err != nil {
				t.Fatal(err)
			}
			f.input[6] = TermExtractionInput{ProjectID: 6}
			if err := service.Run(context.Background(), groupID); err != nil {
				t.Fatal(err)
			}
			if len(f.paid) != 1 || f.paid[0].ProjectID != 2 || len(f.paid[0].ContextTerms) != 0 ||
				f.children[0].Status != tasks.StatusSucceeded || f.children[0].SkippedReason != biz.ReasonNoSavedOriginalText || f.children[1].Status != tasks.StatusSucceeded {
				t.Fatal("skipped first chapter stranded remaining work", f.children, f.paid)
			}
		})
	}
}

func TestTermGroupResumesYieldWithSuccessfulFirstChapter(t *testing.T) {
	f, service := newTermTasksFixture(t)
	groupID, err := service.Start(context.Background(), biz.Actor{ID: 9}, 8,
		[]TermTaskProject{{ID: 2}, {ID: 6}})
	if err != nil {
		t.Fatal(err)
	}
	firstResult := &TermExtractionResult{Proposals: []ProposedTerm{{Source: "Tokyo", Target: "东京", Type: 2}}}
	f.children[0].Status, f.children[0].Result = tasks.StatusSucceeded, firstResult
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := service.Run(ctx, groupID); !errors.Is(err, ErrTermTaskYield) || len(f.paid) != 0 {
		t.Fatal("slice did not yield before another paid call", err, f.paid)
	}
	if err := service.Run(context.Background(), groupID); err != nil {
		t.Fatal(err)
	}
	if len(f.paid) != 1 || f.paid[0].ProjectID != 6 || f.children[0].Result != firstResult ||
		len(f.paid[0].ContextTerms) != 1 || f.paid[0].ContextTerms[0].Source != "Tokyo" || f.children[1].Status != tasks.StatusSucceeded {
		t.Fatal("resuming repeated completed work or lost context", f.children, f.paid)
	}
}
