package data

import (
	"context"
	"encoding/json"

	"github.com/riverqueue/river"

	"poncis/backend/internal/biz/automation"
	"poncis/backend/internal/biz/editing"
	entmodel "poncis/backend/internal/data/ent"
	"poncis/backend/internal/data/ent/prefilltask"
	"poncis/backend/internal/data/postgres"
)

// The two failures below are the ones the automation layer writes when a model answer was unusable;
// only they may drop a stored response, because every other failure keeps a reusable answer.
const (
	invalidModelOutputCode = "invalid_model_output"
	invalidResultCode      = "invalid_result"
)

// EmptyDiscovery reuses a completed recognition of an empty current source set.
func (w *automationWriter) EmptyDiscovery(ctx context.Context, version editing.FileVersion) (bool, error) {
	confirmed, err := emptyDiscoveryVersions(ctx, w.tx, []editing.FileVersion{version})
	return confirmed[version.ID], err
}

// ClaimTask moves one task to running, but never re-runs a terminal task.
func (r *AutomationRepository) ClaimTask(ctx context.Context, id int64) (automation.PrefillTask, bool, error) {
	claimed, err := postgres.ORM(r.db).PrefillTask.UpdateOneID(id).
		Where(prefilltask.StatusNotIn("cancelled", "succeeded", "failed", "awaiting_save")).
		SetStatus("running").
		AddAttempt(1).
		ClearError().
		Save(ctx)
	if entmodel.IsNotFound(err) {
		return automation.PrefillTask{}, false, nil
	}
	if err != nil {
		return automation.PrefillTask{}, false, storageError(err)
	}
	value, err := taskValue(claimed)
	if err != nil {
		return automation.PrefillTask{}, false, storageError(err)
	}
	return value, true, nil
}

// SaveTaskResponse stores the first response of one task together with its metadata, and reports the
// response that won instead of overwriting it.
func (r *AutomationRepository) SaveTaskResponse(ctx context.Context, id int64, result automation.ModelResult, metadata automation.ModelMetadata) (automation.PrefillTask, error) {
	client := postgres.ORM(r.db)
	encoded, err := json.Marshal(result)
	if err != nil {
		return automation.PrefillTask{}, err
	}
	meta, err := json.Marshal(metadata)
	if err != nil {
		return automation.PrefillTask{}, err
	}
	// An empty stored result is the only state this conditional write may fill.
	row, err := client.PrefillTask.UpdateOneID(id).
		Where(prefilltask.ResultJSONIsNil()).
		SetResultJSON(encoded).
		SetModelRequestMetadata(meta).
		Save(ctx)
	if entmodel.IsNotFound(err) {
		row, err = client.PrefillTask.Query().Where(prefilltask.IDEQ(id)).Only(ctx)
	}
	if err != nil {
		return automation.PrefillTask{}, storageError(err)
	}
	value, err := taskValue(row)
	return value, storageError(err)
}

// FailTask records one failure without ever overwriting a terminal task.
func (r *AutomationRepository) FailTask(ctx context.Context, id int64, code string) error {
	err := postgres.ORM(r.db).PrefillTask.Update().
		Where(prefilltask.IDEQ(id), prefilltask.StatusNotIn("cancelled", "succeeded", "awaiting_save")).
		SetStatus("failed").
		SetError(code).
		Exec(ctx)
	return storageError(err)
}

// Operation runs one idempotent admission inside this transaction. The callback answers with the bare
// identifiers, which are serialized here so nothing above the data layer sees the operation record.
func (w *automationWriter) Operation(ctx context.Context, projectID int64, actorID int64, kind string, key string, in any, run func() ([]int64, error)) ([]int64, error) {
	result, err := postgres.Operation(ctx, w.tx, projectID, actorID, kind, key, in, func() (json.RawMessage, error) {
		values, err := run()
		if err != nil {
			return nil, err
		}
		ids := make([]jsonID, len(values))
		for i, id := range values {
			ids[i] = jsonID(id)
		}
		return json.Marshal(struct {
			TaskIDs []jsonID `json:"task_ids"`
		}{TaskIDs: ids})
	})
	if err != nil {
		return nil, err
	}
	var answer struct {
		TaskIDs []jsonID `json:"task_ids"`
	}
	if err := json.Unmarshal(result, &answer); err != nil {
		return nil, err
	}
	ids := make([]int64, len(answer.TaskIDs))
	for i, id := range answer.TaskIDs {
		ids[i] = int64(id)
	}
	return ids, nil
}

// EnqueueTask inserts one explicit page attempt in the task's transaction.
func (w *automationWriter) EnqueueTask(ctx context.Context, id int64) error {
	_, err := w.queue.InsertTx(ctx, w.tx, PrefillArgs{TaskID: id}, &river.InsertOpts{MaxAttempts: 1})
	return err
}

// EnqueueTaskBatch retries infrastructure interruptions while keeping paid page failures terminal.
func (w *automationWriter) EnqueueTaskBatch(ctx context.Context, ids []int64) error {
	_, err := w.queue.InsertTx(ctx, w.tx, PrefillBatchArgs{TaskIDs: ids}, &river.InsertOpts{MaxAttempts: 3})
	return err
}

// LockTask locks the chapter and page before the task, matching page deletion's lock order.
func (w *automationWriter) LockTask(ctx context.Context, id int64) (automation.PrefillTask, error) {
	query := postgres.ORM(w.tx).PrefillTask.Query().Where(prefilltask.IDEQ(id))
	owner, err := query.Clone().Select(prefilltask.FieldFileVersionID).Only(ctx)
	if err != nil {
		return automation.PrefillTask{}, err
	}
	if _, err = w.LockPage(ctx, owner.FileVersionID); err != nil {
		return automation.PrefillTask{}, err
	}
	row, err := query.ForUpdate().Only(ctx)
	if err != nil {
		return automation.PrefillTask{}, err
	}
	return taskValue(row)
}

// CancelTask records one cancellation.
func (w *automationWriter) CancelTask(ctx context.Context, value automation.PrefillTask) (automation.PrefillTask, error) {
	client := postgres.ORM(w.tx)
	row, err := client.PrefillTask.UpdateOneID(value.ID).SetStatus("cancelled").Save(ctx)
	if err != nil {
		return automation.PrefillTask{}, err
	}
	return taskValue(row)
}

// StageTask records model completion without changing saved originals or translations.
func (w *automationWriter) StageTask(ctx context.Context, value automation.PrefillTask) error {
	if err := postgres.ORM(w.tx).PrefillTask.UpdateOneID(value.ID).
		SetStatus("awaiting_save").ClearError().Exec(ctx); err != nil {
		return err
	}
	return postgres.Notify(ctx, w.tx, value.ProjectID, value.ID, "prefill")
}

// FinishTask stores the applied item keys, the counts, the terminal status and the notification in
// this one transaction.
func (w *automationWriter) FinishTask(ctx context.Context, value automation.PrefillTask, filled int, skipped int, applied map[string]int64) error {
	stored := make(map[string]jsonID, len(applied))
	for key, id := range applied {
		stored[key] = jsonID(id)
	}
	encoded, err := json.Marshal(stored)
	if err != nil {
		return err
	}
	update := postgres.ORM(w.tx).PrefillTask.UpdateOneID(value.ID).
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
	return postgres.Notify(ctx, w.tx, value.ProjectID, value.ID, "prefill")
}

// CreateTask writes one admitted prefill task; the database owns status, counts, error and creation
// time, and the worker job is enqueued by the caller in this same transaction.
func (w *automationWriter) CreateTask(ctx context.Context, projectID int64, targetID int64, actorID int64, key string, in automation.Input) (automation.PrefillTask, error) {
	client := postgres.ORM(w.tx)
	encoded, err := encodePrefillInput(in)
	if err != nil {
		return automation.PrefillTask{}, err
	}
	row, err := client.PrefillTask.Create().
		SetProjectID(projectID).
		SetFileVersionID(in.FileVersionID).
		SetTargetID(targetID).
		SetInitiatedBy(actorID).
		SetStatus("queued").
		SetInputJSON(encoded).
		SetRequestKey(key).
		Save(ctx)
	if err != nil {
		return automation.PrefillTask{}, err
	}
	row, err = client.PrefillTask.Query().Where(prefilltask.IDEQ(row.ID)).Only(ctx)
	if err != nil {
		return automation.PrefillTask{}, err
	}
	return taskValue(row)
}

// RetryTask requeues one failed task in this transaction: the row goes back to queued with its error
// cleared, and the worker job is inserted with it. Only a structurally unusable answer is discarded,
// because every other failure keeps a response worth reusing.
func (w *automationWriter) RetryTask(ctx context.Context, value automation.PrefillTask) (automation.PrefillTask, error) {
	client := postgres.ORM(w.tx)
	requeue := client.PrefillTask.UpdateOneID(value.ID).
		SetStatus("queued").
		ClearError()
	if value.Error != nil && *value.Error == invalidModelOutputCode {
		requeue = requeue.ClearResultJSON().ClearModelRequestMetadata()
	}
	row, err := requeue.Save(ctx)
	if err != nil {
		return automation.PrefillTask{}, err
	}
	if err := w.EnqueueTask(ctx, value.ID); err != nil {
		return automation.PrefillTask{}, err
	}
	return taskValue(row)
}
