package delivery

import (
	"testing"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/tasks"
)

func TestExportTaskActionsRequireExportPermissionAndCurrentTarget(t *testing.T) {
	task := ExportTask{Base: tasks.Base{ID: 1, ProjectID: 2, InitiatedBy: 9, Status: tasks.StatusFailed}}
	ctx := tasks.ActionContext{Access: tasks.Access{Actor: biz.Actor{ID: 9}, Projects: map[int64]tasks.Permissions{2: {Read: true, Export: true}}}, TargetExists: true}
	if !task.Actions(ctx).CanRetry {
		t.Fatal("failed export must allow retry")
	}
	ctx.TargetExists = false
	if task.Actions(ctx).CanRetry {
		t.Fatal("deleted target cannot be retried")
	}
	ctx.TargetExists = true
	for _, permission := range []tasks.Permissions{{Read: true}, {Export: true}, {Read: true, Source: true, Translation: true, Prefill: true, Manage: true}} {
		ctx.Access.Projects[2] = permission
		if task.Actions(ctx).CanRetry {
			t.Fatal("export requires both read and export permission")
		}
		task.Status = tasks.StatusRunning
		if task.Actions(ctx).CanCancel {
			t.Fatal("export cancellation requires export permission")
		}
		task.Status = tasks.StatusFailed
	}
	ctx.Access.Projects[2] = tasks.Permissions{Read: true, Export: true}
	for _, status := range []string{tasks.StatusQueued, tasks.StatusRunning, tasks.StatusSucceeded, tasks.StatusFailed, tasks.StatusCancelled} {
		task.Status = status
		if task.Actions(ctx).CanCancel != (status == tasks.StatusRunning) {
			t.Fatalf("wrong cancellation for %s", status)
		}
	}
}

func TestExportTaskMetadataUsesSharedActorAndLifecycle(t *testing.T) {
	base := tasks.Base{ID: 1, ProjectID: 2, InitiatedBy: 9, RetryCount: 3, StorageBytes: 4, Status: tasks.StatusSucceeded, Kind: "stale"}
	task := ExportTask{Base: base}
	base.Kind = tasks.KindExport
	if got := task.Metadata(); got != base {
		t.Fatalf("wrong metadata: %#v", got)
	}
}
