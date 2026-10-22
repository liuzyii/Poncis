package tasks

import (
	"errors"
	"testing"
	"time"

	"poncis/backend/internal/biz"
)

func TestResultIdentityRejectsReusedTasksAndCrossAccountDelivery(t *testing.T) {
	base := Base{ID: 31, Kind: KindAnalysis, ProjectID: 2, InitiatedBy: 7, QueuedAt: time.UnixMilli(1234)}
	for _, test := range []struct {
		name   string
		change func(*Metadata)
	}{
		{"task", func(value *Metadata) { value.ID++ }},
		{"kind", func(value *Metadata) { value.Kind = KindPrefill }},
		{"project", func(value *Metadata) { value.ProjectID++ }},
		{"initiator", func(value *Metadata) { value.InitiatedBy++ }},
		{"reused id after rebuild", func(value *Metadata) { value.QueuedAt = value.QueuedAt.Add(time.Millisecond) }},
	} {
		t.Run(test.name, func(t *testing.T) {
			other := base
			test.change(&other)
			if base.SameIdentity(other) || other.SameIdentity(base) {
				t.Fatal("different execution identities were accepted", base, other)
			}
		})
	}
	for _, incomplete := range []Base{
		{}, {ID: base.ID}, {ID: base.ID, Kind: base.Kind, ProjectID: base.ProjectID, InitiatedBy: base.InitiatedBy},
	} {
		if incomplete.SameIdentity(incomplete) {
			t.Fatal("incomplete execution identity accepted itself", incomplete)
		}
	}
	other := base
	other.QueuedAt = base.QueuedAt.In(time.FixedZone("test offset", 8*60*60))
	other.Status = StatusSucceeded
	if !base.SameIdentity(other) {
		t.Fatal("a lifecycle change or equivalent timestamp changed task identity")
	}
}

func TestAdmissionChecksScopeAndInitialState(t *testing.T) {
	if err := (Admission{Kind: KindExport, Scope: "project", ProjectID: 2, ActorID: 7,
		Drafts: []Draft{{ProjectID: 2}}}).Validate(); err != nil {
		t.Fatal("project export requires no page", err)
	}
	admission := Admission{Kind: KindAnalysis, Scope: "page", ProjectID: 2, PageID: 3, ActorID: 7,
		Drafts: []Draft{{ProjectID: 2, PageID: 3}}}
	if err := admission.Validate(); err != nil {
		t.Fatal(err)
	}
	admission.Drafts[0].PageID = 4
	if err := admission.Validate(); err == nil {
		t.Fatal("target escaped its admitted page")
	}
	admission.Drafts[0].PageID, admission.Drafts[0].SkipReason = 3, biz.ReasonNoSavedOriginalText
	if err := admission.Validate(); err == nil {
		t.Fatal("page inference cannot start completed")
	}
	admission = Admission{Kind: KindTerms, Scope: "project", ProjectID: 2, ActorID: 7,
		Drafts: []Draft{{ProjectID: 2, SkipReason: biz.ReasonNoSavedOriginalText}}}
	if err := admission.Validate(); err != nil {
		t.Fatal("empty chapter skip was refused", err)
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
	factory := func(base Metadata) (Task, error) { return permissionTask{base}, nil }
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
