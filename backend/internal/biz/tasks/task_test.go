package tasks

import (
	"errors"
	"testing"

	"poncis/backend/internal/biz"
)

func TestRecordRequiresDistinctTargetsInItsAdmittedScope(t *testing.T) {
	if err := (Record{Kind: KindExport, Scope: "project", ProjectID: 2, ActorID: 7,
		Targets: []Target{{TaskID: 10, ProjectID: 2}}}).Validate(); err != nil {
		t.Fatal("project export must not require a page target", err)
	}
	record := Record{Kind: KindAnalysis, Scope: "page", ProjectID: 2, PageID: 3, ActorID: 7,
		Targets: []Target{{TaskID: 10, ProjectID: 2, PageID: 3}}}
	if err := record.Validate(); err != nil {
		t.Fatal(err)
	}
	record.Targets = append(record.Targets, record.Targets[0])
	if err := record.Validate(); err == nil {
		t.Fatal("one receipt was admitted twice")
	}
	record.Targets = record.Targets[:1]
	record.Targets[0].PageID = 4
	if err := record.Validate(); err == nil {
		t.Fatal("target escaped its admitted page")
	}
}

func TestTaskCommandsUseCurrentOwnerAndLifecycle(t *testing.T) {
	owner, other := biz.Actor{ID: 7}, biz.Actor{ID: 8}
	for _, state := range []string{StatusQueued, StatusRunning, StatusSucceeded, StatusFailed, StatusCancelled} {
		t.Run(state, func(t *testing.T) {
			base := Base{InitiatedBy: owner.ID, Status: state}
			if (base.CheckCancel(owner) == nil) != (state == StatusRunning) {
				t.Fatal("cancellation did not use current state")
			}
			if (base.CheckRetry(owner) == nil) != (state == StatusFailed) {
				t.Fatal("retry did not use current state")
			}
			var denied *biz.Error
			if !errors.As(base.CheckCancel(other), &denied) || denied.Code != biz.CodeForbidden {
				t.Fatal("another user's task can be controlled")
			}
			if (base.CheckRetry(biz.Actor{ID: 8, Admin: true}) == nil) != (state == StatusFailed) {
				t.Fatal("administrator bypassed lifecycle rather than ownership")
			}
		})
	}
}

type permissionTask struct{ Base }

func (t permissionTask) Metadata() Metadata { return t.Base }
func (t permissionTask) Actions(ctx ActionContext) Actions {
	p := ctx.Access.Projects[t.ProjectID]
	return t.Evaluate(ctx, p.Read && p.Source, p.Read && p.Prefill)
}

func TestGroupActionsUseCompleteScopeAndSeparateExecutionFromCancellation(t *testing.T) {
	factory := func(base Metadata, _ string) (Task, error) { return permissionTask{base}, nil }
	access := Access{Actor: biz.Actor{ID: 7}, Projects: map[int64]Permissions{
		1: {Read: true, Source: true, Prefill: true},
		2: {Read: true, Prefill: true},
	}}
	group := Group{InitiatedBy: 7, Status: StatusRunning, Counts: Counts{Failed: 1, Running: 1}}
	facts := GroupFacts{ProjectIDs: []int64{1, 2}, RetryableFailure: true}
	actions, err := GroupActions(factory, access, group, facts)
	if err != nil || actions.CanRetry || !actions.CanCancel || actions.CanDelete {
		t.Fatal("group controls ignored another chapter or coupled cancel to editing", actions, err)
	}
	access.Projects[2] = access.Projects[1]
	actions, err = GroupActions(factory, access, group, facts)
	if err != nil || !actions.CanRetry || !actions.CanCancel {
		t.Fatal("independent failed members of a running batch cannot retry", actions, err)
	}
	facts.RetryableFailure = false
	actions, _ = GroupActions(factory, access, group, facts)
	if actions.CanRetry {
		t.Fatal("removed targets still allow a retry")
	}
	group.Counts = Counts{Queued: 2}
	actions, _ = GroupActions(factory, access, group, facts)
	if actions.CanCancel || !actions.CanDelete {
		t.Fatal("queued group cancellation or deletion changed", actions)
	}
}
