package automation

import (
	"context"

	"poncis/backend/internal/biz/automation"
	"poncis/backend/internal/biz/tasks"
	"poncis/backend/internal/data/postgres"
	enttask "poncis/backend/internal/data/postgres/ent/task"
	tasksdata "poncis/backend/internal/data/postgres/tasks"
)

// ClaimAnalysis grants execution exactly once. A terminal task is never reset or recomputed.
func (r *AutomationRepository) ClaimAnalysis(ctx context.Context, id int64) (automation.AnalysisTask, bool, error) {
	meta, claimed, err := tasksdata.ClaimMetadata(ctx, r.db, id)
	if err != nil || !claimed {
		return automation.AnalysisTask{}, false, postgres.StorageError(err)
	}
	value, err := readAnalysisTask(ctx, r.db, id, false)
	if err != nil {
		return automation.AnalysisTask{}, false, postgres.StorageError(err)
	}
	meta.Kind, meta.ProjectID, meta.InitiatedBy, meta.RetryCount = value.Kind, value.ProjectID, value.InitiatedBy, value.RetryCount
	value.Base = meta
	return value, true, nil
}

// FailAnalysis closes an unfinished receipt and reports whether this call made the transition.
// Failure detail belongs to the process log, not the row.
func (r *AutomationRepository) FailAnalysis(ctx context.Context, id int64) (bool, error) {
	changed, err := tasksdata.FinishMetadata(ctx, r.db, id, tasks.StatusFailed, 0)
	return changed, postgres.StorageError(err)
}

// LockAnalysis locks the current page before the shared receipt, matching deletion and editing order.
func (w *automationWriter) LockAnalysis(ctx context.Context, id int64) (automation.AnalysisTask, error) {
	row, err := postgres.ORM(w.tx).Task.Query().
		Where(enttask.IDEQ(id)).Select(enttask.FieldPageID).Only(ctx)
	if err != nil {
		return automation.AnalysisTask{}, err
	}
	if row.PageID == nil {
		return automation.AnalysisTask{}, postgres.ErrInvalid("Task has no page")
	}
	if _, err := w.LockPage(ctx, *row.PageID); err != nil {
		return automation.AnalysisTask{}, err
	}
	return readAnalysisTask(ctx, w.tx, id, true)
}

// CancelAnalysis closes the task whose current state the business command has checked.
func (w *automationWriter) CancelAnalysis(ctx context.Context, value automation.AnalysisTask) (automation.AnalysisTask, error) {
	if _, err := tasksdata.FinishMetadata(ctx, w.tx, value.ID, tasks.StatusCancelled, 0); err != nil {
		return automation.AnalysisTask{}, err
	}
	return readAnalysisTask(ctx, w.tx, value.ID, false)
}

// CompleteAnalysis closes the receipt; the page result stays in memory for direct delivery.
func (w *automationWriter) CompleteAnalysis(ctx context.Context, value automation.AnalysisTask) (automation.AnalysisTask, error) {
	if _, err := tasksdata.FinishMetadata(ctx, w.tx, value.ID, tasks.StatusSucceeded, 0); err != nil {
		return automation.AnalysisTask{}, err
	}
	if err := postgres.Notify(ctx, w.tx, value.ProjectID, value.ID, tasks.KindAnalysis); err != nil {
		return automation.AnalysisTask{}, err
	}
	return readAnalysisTask(ctx, w.tx, value.ID, false)
}

// CreateAnalysis admits the shared receipt and its page detail in this transaction with one identity.
func (w *automationWriter) CreateAnalysis(ctx context.Context, projectID, fileID, actorID int64, retryCount int) (automation.AnalysisTask, error) {
	meta, err := tasksdata.CreateMetadata(ctx, w.tx, tasks.Metadata{Kind: tasks.KindAnalysis,
		ProjectID: projectID, InitiatedBy: actorID, RetryCount: retryCount})
	if err != nil {
		return automation.AnalysisTask{}, err
	}
	return automation.AnalysisTask{Base: meta, PageID: fileID}, nil
}
