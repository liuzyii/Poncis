package data

import (
	"context"

	"github.com/riverqueue/river"

	"poncis/backend/internal/biz/automation"
	"poncis/backend/internal/biz/tasks"
	enttaskitem "poncis/backend/internal/data/ent/taskitem"
	"poncis/backend/internal/data/postgres"
)

// ClaimTask grants execution exactly once; retries are new task rows.
func (r *AutomationRepository) ClaimTask(ctx context.Context, id int64) (automation.PrefillTask, bool, error) {
	meta, claimed, err := claimTaskMetadata(ctx, r.db, id, tasks.KindPrefill)
	if err != nil || !claimed {
		return automation.PrefillTask{}, false, storageError(err)
	}
	value, err := readPrefillTask(ctx, r.db, id, false)
	if err != nil {
		return automation.PrefillTask{}, false, storageError(err)
	}
	meta.Kind, meta.ProjectID, meta.InitiatedBy, meta.RetryCount = value.Kind, value.ProjectID, value.InitiatedBy, value.RetryCount
	value.Base = meta
	return value, true, nil
}

// FailTask closes an unfinished receipt and reports whether this call made the transition.
// Failure detail belongs to the process log, not the row.
func (r *AutomationRepository) FailTask(ctx context.Context, id int64) (bool, error) {
	changed, err := finishTaskMetadata(ctx, r.db, id, tasks.KindPrefill, tasks.StatusFailed, 0)
	return changed, storageError(err)
}

// EnqueueTask inserts one explicit page attempt in the task's transaction.
func (w *automationWriter) EnqueueTask(ctx context.Context, id int64) error {
	_, err := w.queue.InsertTx(ctx, w.tx, TaskArgs{TaskID: id}, &river.InsertOpts{MaxAttempts: 3, Queue: PrefillQueue})
	return err
}

// Every page receives its own queue job and can progress independently.
func (w *automationWriter) EnqueueTaskBatch(ctx context.Context, ids []int64) error {
	for _, id := range ids {
		if err := w.EnqueueTask(ctx, id); err != nil {
			return err
		}
	}
	return nil
}

// LockTask locks the page before the shared receipt, matching page deletion's lock order.
func (w *automationWriter) LockTask(ctx context.Context, id int64) (automation.PrefillTask, error) {
	row, err := postgres.ORM(w.tx).TaskItem.Query().
		Where(enttaskitem.TaskIDEQ(id)).Select(enttaskitem.FieldPageID).Only(ctx)
	if err != nil {
		return automation.PrefillTask{}, err
	}
	if row.PageID == nil {
		return automation.PrefillTask{}, postgres.ErrInvalid("Task item has no page")
	}
	if _, err := w.LockPage(ctx, *row.PageID); err != nil {
		return automation.PrefillTask{}, err
	}
	return readPrefillTask(ctx, w.tx, id, true)
}

// CancelTask only changes an unfinished execution receipt.
func (w *automationWriter) CancelTask(ctx context.Context, value automation.PrefillTask) (automation.PrefillTask, error) {
	if _, err := finishTaskMetadata(ctx, w.tx, value.ID, tasks.KindPrefill, tasks.StatusCancelled, 0); err != nil {
		return automation.PrefillTask{}, err
	}
	return readPrefillTask(ctx, w.tx, value.ID, false)
}

// CompleteTask closes the receipt; the produced count stays in the execution log and the
// transient result, never on the page detail row.
func (w *automationWriter) CompleteTask(ctx context.Context, value automation.PrefillTask) (automation.PrefillTask, error) {
	if _, err := finishTaskMetadata(ctx, w.tx, value.ID, tasks.KindPrefill, tasks.StatusSucceeded, 0); err != nil {
		return automation.PrefillTask{}, err
	}
	if err := postgres.Notify(ctx, w.tx, value.ProjectID, value.ID, tasks.KindPrefill); err != nil {
		return automation.PrefillTask{}, err
	}
	return readPrefillTask(ctx, w.tx, value.ID, false)
}

// CreateTask admits the shared receipt and its page detail with one identity.
func (w *automationWriter) CreateTask(ctx context.Context, projectID, actorID int64, in automation.Input) (automation.PrefillTask, error) {
	meta, err := createTaskMetadata(ctx, w.tx, tasks.Metadata{Kind: tasks.KindPrefill, ProjectID: projectID, InitiatedBy: actorID})
	if err != nil {
		return automation.PrefillTask{}, err
	}
	return automation.PrefillTask{Base: meta, PageID: in.PageID}, nil
}

// RetryTask records a new execution; business input is read when that execution starts.
func (w *automationWriter) RetryTask(ctx context.Context, value automation.PrefillTask) (automation.PrefillTask, error) {
	meta, err := createTaskMetadata(ctx, w.tx, tasks.Metadata{Kind: tasks.KindPrefill, ProjectID: value.ProjectID, InitiatedBy: value.InitiatedBy, RetryCount: value.RetryCount + 1})
	if err != nil {
		return automation.PrefillTask{}, err
	}
	return automation.PrefillTask{Base: meta, PageID: value.PageID}, nil
}
