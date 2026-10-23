package tasks

import (
	"context"

	"entgo.io/ent/dialect"

	entsql "entgo.io/ent/dialect/sql"

	"poncis/backend/internal/biz/tasks"
	"poncis/backend/internal/data/postgres"
	enttask "poncis/backend/internal/data/postgres/ent/task"
)

// taskMetadataRow mirrors the shared execution table. Detail tables never copy these columns.
// Lifecycle times are stored as Unix milliseconds, so the row keeps integers and the business
// value converts at the persistence boundary.
type taskMetadataRow struct {
	ID           int64  `db:"id"`
	Status       string `db:"status"`
	StorageBytes int64  `db:"storage_bytes"`
	QueuedAt     int64  `db:"queued_at"`
	StartedAt    *int64 `db:"started_at"`
	FinishedAt   *int64 `db:"finished_at"`
}

var metadataColumns = []string{enttask.FieldID, enttask.FieldStatus, enttask.FieldStorageBytes,
	enttask.FieldQueuedAt, enttask.FieldStartedAt, enttask.FieldFinishedAt}

func taskMetadataValue(row taskMetadataRow) tasks.Metadata {
	return tasks.Metadata{ID: row.ID,
		Status: row.Status, StorageBytes: row.StorageBytes,
		QueuedAt: postgres.Time(row.QueuedAt), StartedAt: postgres.TimePointer(row.StartedAt),
		FinishedAt: postgres.TimePointer(row.FinishedAt)}
}

// claimTaskMetadata moves exactly one queued task to running. A redelivery after the first claim
// reports false, so no second paid call starts from the same receipt. The guarded UPDATE and its
// RETURNING row stay one statement, so the database clock and the claimed receipt cannot diverge.
func ClaimMetadata(ctx context.Context, db postgres.DBTX, id int64) (tasks.Metadata, bool, error) {
	update := entsql.Dialect(dialect.Postgres).Update(enttask.Table).
		Set(enttask.FieldStatus, tasks.StatusRunning).
		Where(entsql.And(
			entsql.EQ(enttask.FieldID, id),
			entsql.EQ(enttask.FieldStatus, tasks.StatusQueued))).
		Returning(metadataColumns...)
	taskStarted(update)
	row, err := postgres.EntOne[taskMetadataRow](ctx, db, update)
	if err != nil {
		if postgres.NoRows(err) {
			return tasks.Metadata{}, false, nil
		}
		return tasks.Metadata{}, false, err
	}
	return taskMetadataValue(row), true, nil
}

// finishTaskMetadata closes a live task once. Storage stays whatever was already recorded unless the
// task succeeded, and a terminal receipt is never rewritten.
func FinishMetadata(ctx context.Context, db postgres.DBTX, id int64, status string, storageBytes int64) (bool, error) {
	changed, err := postgres.ORM(db).Task.Update().
		Where(enttask.IDEQ(id), enttask.StatusIn(tasks.StatusQueued, tasks.StatusRunning)).
		SetStatus(status).
		Modify(MarkFinished).
		Modify(func(update *entsql.UpdateBuilder) {
			update.Set(enttask.FieldStorageBytes, postgres.Case(
				postgres.Compare(status, entsql.OpEQ, tasks.StatusSucceeded),
				postgres.Call(postgres.Greatest, postgres.Column(enttask.FieldStorageBytes), storageBytes),
				postgres.Column(enttask.FieldStorageBytes)))
		}).
		Save(ctx)
	if err != nil {
		return false, err
	}
	return changed == 1, nil
}

// FailMetadata closes only the execution generation that observed the failure.
// The identity predicate and status change must share one UPDATE: a separate
// application read cannot protect a replacement between that read and the write.
func FailMetadata(ctx context.Context, db postgres.DBTX, expected tasks.Metadata) (bool, error) {
	if expected.ID <= 0 || expected.ProjectID <= 0 || expected.QueuedAt.IsZero() {
		return false, nil
	}
	changed, err := postgres.ORM(db).Task.Update().
		Where(enttask.IDEQ(expected.ID), enttask.ProjectIDEQ(expected.ProjectID),
			enttask.QueuedAtEQ(expected.QueuedAt.UnixMilli()), enttask.StatusIn(tasks.StatusQueued, tasks.StatusRunning)).
		SetStatus(tasks.StatusFailed).
		Modify(MarkFinished).
		Save(ctx)
	if err != nil {
		return false, err
	}
	return changed == 1, nil
}
