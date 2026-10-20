package automation

import (
	"testing"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/tasks"
)

func TestAutomationTaskActionsRespectConcretePermissions(t *testing.T) {
	types := []struct {
		name       string
		make       func(tasks.Base) tasks.Task
		execute    tasks.Permissions
		cancelOnly tasks.Permissions
	}{
		{"analysis", func(b tasks.Base) tasks.Task { return AnalysisTask{Base: b} }, tasks.Permissions{Read: true, Source: true, Prefill: true}, tasks.Permissions{Read: true, Prefill: true}},
		{"prefill", func(b tasks.Base) tasks.Task { return PrefillTask{Base: b} }, tasks.Permissions{Read: true, Translation: true, Prefill: true}, tasks.Permissions{Read: true, Prefill: true}},
		{"terms", func(b tasks.Base) tasks.Task { return TermTask{Base: b} }, tasks.Permissions{Read: true, Manage: true}, tasks.Permissions{Read: true}},
	}
	for _, kind := range types {
		t.Run(kind.name, func(t *testing.T) {
			base := tasks.Base{ID: 1, ProjectID: 2, InitiatedBy: 9, Status: tasks.StatusFailed}
			ctx := tasks.ActionContext{Access: tasks.Access{Actor: biz.Actor{ID: 9}, Projects: map[int64]tasks.Permissions{2: kind.execute}}, TargetExists: true}
			if !kind.make(base).Actions(ctx).CanRetry {
				t.Fatal("failed task with execution permission must be retryable")
			}
			ctx.TargetExists = false
			if kind.make(base).Actions(ctx).CanRetry {
				t.Fatal("deleted target must not be retryable")
			}
			ctx.TargetExists = true
			ctx.Access.Projects[2] = kind.cancelOnly
			if kind.make(base).Actions(ctx).CanRetry {
				t.Fatal("cancellation permission cannot grant retry")
			}
			base.Status = tasks.StatusRunning
			expectedCancel := kind.name != "terms"
			if kind.make(base).Actions(ctx).CanCancel != expectedCancel {
				t.Fatal("wrong cancellation permission")
			}
			ctx.Access.Projects[2] = kind.execute
			for _, status := range []string{tasks.StatusQueued, tasks.StatusSucceeded, tasks.StatusFailed, tasks.StatusCancelled} {
				base.Status = status
				if kind.make(base).Actions(ctx).CanCancel {
					t.Fatalf("cannot cancel %s task", status)
				}
			}
			ctx.Access.Projects[2] = tasks.Permissions{Source: true, Translation: true, Prefill: true, Manage: true}
			base.Status = tasks.StatusFailed
			if kind.make(base).Actions(ctx).CanRetry {
				t.Fatal("read permission is required")
			}
		})
	}
}

func TestPageAutomationRetryUsesTypedItemEntry(t *testing.T) {
	base := tasks.Base{ProjectID: 2, InitiatedBy: 9, Status: tasks.StatusFailed}
	ctx := tasks.ActionContext{Access: tasks.Access{Actor: biz.Actor{ID: 9}, Projects: map[int64]tasks.Permissions{2: {Read: true, Source: true, Translation: true, Prefill: true}}}, TargetExists: true, Scope: "page"}
	for _, task := range []tasks.Task{AnalysisTask{Base: base}, PrefillTask{Base: base}} {
		ctx.GroupAction = false
		if !task.Actions(ctx).CanRetry {
			t.Fatal("typed page endpoint must allow retry")
		}
		ctx.GroupAction = true
		if task.Actions(ctx).CanRetry {
			t.Fatal("page group must not dispatch a batch retry")
		}
		ctx.Scope = "project"
		if !task.Actions(ctx).CanRetry {
			t.Fatal("chapter batch must allow retry")
		}
		ctx.Scope = "page"
	}
}

func TestTermTaskActionsRespectGroupExecution(t *testing.T) {
	task := TermTask{Base: tasks.Base{ProjectID: 2, InitiatedBy: 9, Status: tasks.StatusFailed}}
	ctx := tasks.ActionContext{Access: tasks.Access{Actor: biz.Actor{ID: 9}, Projects: map[int64]tasks.Permissions{2: {Read: true, Manage: true}}}, TargetExists: true, GroupActive: true}
	if task.Actions(ctx).CanRetry {
		t.Fatal("an active term group cannot start a replacement group")
	}
	ctx.GroupActive = false
	if !task.Actions(ctx).CanRetry {
		t.Fatal("settled failed chapter must be retryable")
	}
	task.Status = tasks.StatusRunning
	ctx.GroupStopped = true
	if task.Actions(ctx).CanCancel {
		t.Fatal("stopped group must not offer child cancellation")
	}
	ctx.GroupStopped = false
	if !task.Actions(ctx).CanCancel {
		t.Fatal("running term task must allow cancellation")
	}
}

func TestAutomationTaskMetadataKeepsConcreteKindAndCommonLifecycle(t *testing.T) {
	base := tasks.Base{ID: 1, ProjectID: 2, InitiatedBy: 9, RetryCount: 3, StorageBytes: 4, Status: tasks.StatusSucceeded, Kind: "stale"}
	for _, row := range []struct {
		task tasks.Task
		kind string
	}{
		{AnalysisTask{Base: base}, tasks.KindAnalysis}, {PrefillTask{Base: base}, tasks.KindPrefill}, {TermTask{Base: base}, tasks.KindTerms},
	} {
		want := base
		want.Kind = row.kind
		if got := row.task.Metadata(); got != want {
			t.Fatalf("wrong shared metadata: %#v", got)
		}
	}
}
