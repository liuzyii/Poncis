package data

import (
	"context"
	"encoding/json"

	"github.com/riverqueue/river"

	"poncis/backend/internal/biz/automation"
	entmodel "poncis/backend/internal/data/ent"
	"poncis/backend/internal/data/ent/analysistask"
	"poncis/backend/internal/data/postgres"
)

// ClaimAnalysis moves one analysis task to running, but never re-runs a terminal one.
func (r *AutomationRepository) ClaimAnalysis(ctx context.Context, id int64) (automation.AnalysisTask, bool, error) {
	claimed, err := postgres.ORM(r.db).AnalysisTask.UpdateOneID(id).
		Where(analysistask.StatusNotIn("cancelled", "succeeded", "failed", "awaiting_save")).
		SetStatus("running").
		ClearError().
		Save(ctx)
	if entmodel.IsNotFound(err) {
		return automation.AnalysisTask{}, false, nil
	}
	if err != nil {
		return automation.AnalysisTask{}, false, storageError(err)
	}
	value, err := analysisValue(claimed)
	if err != nil {
		return automation.AnalysisTask{}, false, storageError(err)
	}
	return value, true, nil
}

// SaveAnalysisResponse stores the first response of one analysis task together with its metadata, and reports
// the response that won instead of overwriting it.
func (r *AutomationRepository) SaveAnalysisResponse(ctx context.Context, id int64, result automation.ModelResult, metadata automation.ModelMetadata) (automation.AnalysisTask, error) {
	client := postgres.ORM(r.db)
	encoded, err := json.Marshal(result)
	if err != nil {
		return automation.AnalysisTask{}, err
	}
	meta, err := json.Marshal(metadata)
	if err != nil {
		return automation.AnalysisTask{}, err
	}
	row, err := client.AnalysisTask.UpdateOneID(id).
		Where(analysistask.ResultJSONIsNil()).
		SetResultJSON(encoded).
		SetModelRequestMetadata(meta).
		Save(ctx)
	if entmodel.IsNotFound(err) {
		row, err = client.AnalysisTask.Query().Where(analysistask.IDEQ(id)).Only(ctx)
	}
	if err != nil {
		return automation.AnalysisTask{}, storageError(err)
	}
	value, err := analysisValue(row)
	return value, storageError(err)
}

// FailAnalysis records one failure without ever overwriting a terminal analysis task.
func (r *AutomationRepository) FailAnalysis(ctx context.Context, id int64, code string) error {
	err := postgres.ORM(r.db).AnalysisTask.Update().
		Where(analysistask.IDEQ(id), analysistask.StatusNotIn("cancelled", "succeeded", "awaiting_save")).
		SetStatus("failed").
		SetError(code).
		Exec(ctx)
	return storageError(err)
}

// EnqueueAnalysis inserts the worker job in the same transaction as the analysis task row. Page analysis is
// attempted once: a retry is an explicit, paid decision, never an implicit one.
func (w *automationWriter) EnqueueAnalysis(ctx context.Context, id int64) error {
	_, err := w.queue.InsertTx(ctx, w.tx, AnalysisArgs{TaskID: id}, &river.InsertOpts{MaxAttempts: 1})
	return err
}

// EnqueueAnalysisBatch persists the ordered task list once with its admission receipt.
func (w *automationWriter) EnqueueAnalysisBatch(ctx context.Context, ids []int64) error {
	_, err := w.queue.InsertTx(ctx, w.tx, AnalysisBatchArgs{TaskIDs: ids}, &river.InsertOpts{MaxAttempts: 3})
	return err
}

// LockAnalysis locks the chapter and page before the task, matching page deletion's lock order.
func (w *automationWriter) LockAnalysis(ctx context.Context, id int64) (automation.AnalysisTask, error) {
	query := postgres.ORM(w.tx).AnalysisTask.Query().Where(analysistask.IDEQ(id))
	owner, err := query.Clone().Select(analysistask.FieldFileVersionID).Only(ctx)
	if err != nil {
		return automation.AnalysisTask{}, err
	}
	if _, err = w.LockPage(ctx, owner.FileVersionID); err != nil {
		return automation.AnalysisTask{}, err
	}
	row, err := query.ForUpdate().Only(ctx)
	if err != nil {
		return automation.AnalysisTask{}, err
	}
	return analysisValue(row)
}

// ChangeAnalysis records a retry or a cancellation. Only an unusable model answer loses its stored
// response, because every other failure keeps an answer worth reusing.
func (w *automationWriter) ChangeAnalysis(ctx context.Context, value automation.AnalysisTask, retry bool) (automation.AnalysisTask, error) {
	client := postgres.ORM(w.tx)
	update := client.AnalysisTask.UpdateOneID(value.ID)
	if retry {
		update = update.SetStatus("queued").ClearError()
		if value.Error != nil && (*value.Error == invalidModelOutputCode || *value.Error == invalidResultCode) {
			update = update.ClearResultJSON().ClearModelRequestMetadata()
		}
	} else {
		update = update.SetStatus("cancelled")
	}
	row, err := update.Save(ctx)
	if err != nil {
		return automation.AnalysisTask{}, err
	}
	return analysisValue(row)
}

// StageAnalysis records a reusable draft while leaving the saved page untouched.
func (w *automationWriter) StageAnalysis(ctx context.Context, value automation.AnalysisTask) error {
	if err := postgres.ORM(w.tx).AnalysisTask.UpdateOneID(value.ID).
		SetStatus("awaiting_save").ClearError().Exec(ctx); err != nil {
		return err
	}
	return postgres.Notify(ctx, w.tx, value.ProjectID, value.ID, "analysis")
}

// FinishAnalysis commits the user's accepted result and applied identities with the page changes.
func (w *automationWriter) FinishAnalysis(ctx context.Context, value automation.AnalysisTask, filled int, skipped int, applied map[string]int64) error {
	stored := make(map[string]jsonID, len(applied))
	for key, id := range applied {
		stored[key] = jsonID(id)
	}
	encoded, err := json.Marshal(stored)
	if err != nil {
		return err
	}
	update := postgres.ORM(w.tx).AnalysisTask.UpdateOneID(value.ID).
		SetStatus("succeeded").
		SetFilledCount(filled).
		SetSkippedCount(skipped).
		SetAppliedItems(encoded).
		ClearError()
	if value.Result != nil {
		result, err := json.Marshal(value.Result)
		if err != nil {
			return err
		}
		update.SetResultJSON(result)
	}
	if err := update.Exec(ctx); err != nil {
		return err
	}
	return postgres.Notify(ctx, w.tx, value.ProjectID, value.ID, "analysis")
}

// CreateAnalysis writes one admitted analysis call with the snapshot it captured.
func (w *automationWriter) CreateAnalysis(ctx context.Context, projectID int64, fileID int64, actorID int64, args automation.AnalyzeArguments, snapshot automation.AnalysisSnapshot, skipped int) (automation.AnalysisTask, error) {
	client := postgres.ORM(w.tx)
	arguments, err := json.Marshal(args)
	if err != nil {
		return automation.AnalysisTask{}, err
	}
	captured, err := encodeAnalysisSnapshot(snapshot)
	if err != nil {
		return automation.AnalysisTask{}, err
	}
	row, err := client.AnalysisTask.Create().
		SetProjectID(projectID).
		SetFileID(fileID).
		SetFileVersionID(args.FileVersionID).
		SetInitiatedBy(actorID).
		SetArguments(arguments).
		SetInputJSON(captured).
		SetStatus("queued").
		SetSkippedCount(skipped).
		Save(ctx)
	if err != nil {
		return automation.AnalysisTask{}, err
	}
	row, err = client.AnalysisTask.Query().Where(analysistask.IDEQ(row.ID)).Only(ctx)
	if err != nil {
		return automation.AnalysisTask{}, err
	}
	return analysisValue(row)
}
