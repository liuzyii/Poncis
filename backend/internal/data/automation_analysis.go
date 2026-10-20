package data

import (
	"context"

	"github.com/riverqueue/river"

	"poncis/backend/internal/biz/automation"
	"poncis/backend/internal/biz/tasks"
	enttaskitem "poncis/backend/internal/data/ent/taskitem"
	"poncis/backend/internal/data/postgres"
)

// ClaimAnalysis grants execution exactly once. A terminal task is never reset or recomputed.
func (r *AutomationRepository) ClaimAnalysis(ctx context.Context, id int64) (automation.AnalysisTask, bool, error) {
	meta, claimed, err := claimTaskMetadata(ctx, r.db, id, tasks.KindAnalysis)
	if err != nil || !claimed {
		return automation.AnalysisTask{}, false, storageError(err)
	}
	value, err := readAnalysisTask(ctx, r.db, id, false)
	if err != nil {
		return automation.AnalysisTask{}, false, storageError(err)
	}
	meta.Kind, meta.ProjectID, meta.InitiatedBy, meta.RetryCount = value.Kind, value.ProjectID, value.InitiatedBy, value.RetryCount
	value.Base = meta
	return value, true, nil
}

// FailAnalysis closes an unfinished receipt and reports whether this call made the transition.
// Failure detail belongs to the process log, not the row.
func (r *AutomationRepository) FailAnalysis(ctx context.Context, id int64) (bool, error) {
	changed, err := finishTaskMetadata(ctx, r.db, id, tasks.KindAnalysis, tasks.StatusFailed, 0)
	return changed, storageError(err)
}

func (w *automationWriter) EnqueueAnalysis(ctx context.Context, id int64) error {
	_, err := w.queue.InsertTx(ctx, w.tx, TaskArgs{TaskID: id}, &river.InsertOpts{MaxAttempts: 3, Queue: PrefillQueue})
	return err
}

// Every batch page owns an independent queue job, so slow pages cannot serialize the chapter.
func (w *automationWriter) EnqueueAnalysisBatch(ctx context.Context, ids []int64) error {
	for _, id := range ids {
		if err := w.EnqueueAnalysis(ctx, id); err != nil {
			return err
		}
	}
	return nil
}

// LockAnalysis locks the current page before the shared receipt, matching deletion and editing order.
func (w *automationWriter) LockAnalysis(ctx context.Context, id int64) (automation.AnalysisTask, error) {
	row, err := postgres.ORM(w.tx).TaskItem.Query().
		Where(enttaskitem.TaskIDEQ(id)).Select(enttaskitem.FieldPageID).Only(ctx)
	if err != nil {
		return automation.AnalysisTask{}, err
	}
	if row.PageID == nil {
		return automation.AnalysisTask{}, postgres.ErrInvalid("Task item has no page")
	}
	if _, err := w.LockPage(ctx, *row.PageID); err != nil {
		return automation.AnalysisTask{}, err
	}
	return readAnalysisTask(ctx, w.tx, id, true)
}

// ChangeAnalysis cancels one live task or creates a fresh retry receipt with the shared identity.
func (w *automationWriter) ChangeAnalysis(ctx context.Context, value automation.AnalysisTask, retry bool) (automation.AnalysisTask, error) {
	if !retry {
		if _, err := finishTaskMetadata(ctx, w.tx, value.ID, tasks.KindAnalysis, tasks.StatusCancelled, 0); err != nil {
			return automation.AnalysisTask{}, err
		}
		return readAnalysisTask(ctx, w.tx, value.ID, false)
	}
	meta, err := createTaskMetadata(ctx, w.tx, tasks.Metadata{Kind: tasks.KindAnalysis,
		ProjectID: value.ProjectID, InitiatedBy: value.InitiatedBy, RetryCount: value.RetryCount + 1})
	if err != nil {
		return automation.AnalysisTask{}, err
	}
	return automation.AnalysisTask{Base: meta, PageID: value.PageID}, nil
}

// CompleteAnalysis closes the receipt; the page result stays in memory for direct delivery.
func (w *automationWriter) CompleteAnalysis(ctx context.Context, value automation.AnalysisTask) (automation.AnalysisTask, error) {
	if _, err := finishTaskMetadata(ctx, w.tx, value.ID, tasks.KindAnalysis, tasks.StatusSucceeded, 0); err != nil {
		return automation.AnalysisTask{}, err
	}
	if err := postgres.Notify(ctx, w.tx, value.ProjectID, value.ID, tasks.KindAnalysis); err != nil {
		return automation.AnalysisTask{}, err
	}
	return readAnalysisTask(ctx, w.tx, value.ID, false)
}

// CreateAnalysis admits the shared receipt and its page detail in this transaction with one identity.
func (w *automationWriter) CreateAnalysis(ctx context.Context, projectID, fileID, actorID int64, retryCount int) (automation.AnalysisTask, error) {
	meta, err := createTaskMetadata(ctx, w.tx, tasks.Metadata{Kind: tasks.KindAnalysis,
		ProjectID: projectID, InitiatedBy: actorID, RetryCount: retryCount})
	if err != nil {
		return automation.AnalysisTask{}, err
	}
	return automation.AnalysisTask{Base: meta, PageID: fileID}, nil
}
