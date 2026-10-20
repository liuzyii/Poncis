package data

import (
	"context"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"

	"poncis/backend/internal/biz/tasks"
	enttask "poncis/backend/internal/data/ent/task"
	"poncis/backend/internal/data/postgres"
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
	RunID        *int64 `db:"run_id"`
}

func taskMetadataValue(row taskMetadataRow) tasks.Metadata {
	return tasks.Metadata{ID: row.ID,
		Status: row.Status, StorageBytes: row.StorageBytes,
		QueuedAt: postgres.Time(row.QueuedAt), StartedAt: postgres.TimePointer(row.StartedAt),
		FinishedAt: postgres.TimePointer(row.FinishedAt)}
}

// createTaskMetadata admits the shared row. The caller inserts its matching detail in the same
// transaction with the returned id, so both tables always agree on one identity. A zero ID is
// omitted from the insert so the database default allocates it, and the database-default queued_at
// is read back through the same RETURNING clause.
func createTaskMetadata(ctx context.Context, db postgres.DBTX, value tasks.Metadata) (tasks.Metadata, error) {
	columns := []string{enttask.FieldStatus, enttask.FieldStorageBytes}
	values := []any{tasks.StatusQueued, value.StorageBytes}
	if value.ID > 0 {
		columns = append([]string{enttask.FieldID}, columns...)
		values = append([]any{value.ID}, values...)
	}
	insert := entsql.Dialect(dialect.Postgres).Insert(enttask.Table).
		Columns(columns...).
		Values(values...).
		Returning(enttask.Columns...)
	row, err := postgres.EntOne[taskMetadataRow](ctx, db, insert)
	if err != nil {
		return tasks.Metadata{}, err
	}
	meta := taskMetadataValue(row)
	meta.Kind, meta.ProjectID, meta.InitiatedBy, meta.RetryCount = value.Kind, value.ProjectID, value.InitiatedBy, value.RetryCount
	return meta, nil
}

// claimTaskMetadata moves exactly one queued task to running. A redelivery after the first claim
// reports false, so no second paid call starts from the same receipt. The guarded UPDATE and its
// RETURNING row stay one statement, so the database clock and the claimed receipt cannot diverge.
func claimTaskMetadata(ctx context.Context, db postgres.DBTX, id int64, _ string) (tasks.Metadata, bool, error) {
	update := entsql.Dialect(dialect.Postgres).Update(enttask.Table).
		Set(enttask.FieldStatus, tasks.StatusRunning).
		Where(entsql.And(
			entsql.EQ(enttask.FieldID, id),
			entsql.EQ(enttask.FieldStatus, tasks.StatusQueued))).
		Returning(enttask.Columns...)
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
func finishTaskMetadata(ctx context.Context, db postgres.DBTX, id int64, _ string, status string, storageBytes int64) (bool, error) {
	changed, err := postgres.ORM(db).Task.Update().
		Where(enttask.IDEQ(id), enttask.StatusIn(tasks.StatusQueued, tasks.StatusRunning)).
		SetStatus(status).
		Modify(taskFinished).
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
