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

// CreateMetadata admits the execution row. Its caller binds the group and target
// in the same transaction. A zero ID uses the database default, and the database-default
// queued_at is read back through the same RETURNING clause.
func CreateMetadata(ctx context.Context, db postgres.DBTX, value tasks.Metadata) (tasks.Metadata, error) {
	columns := []string{enttask.FieldStatus, enttask.FieldStorageBytes}
	values := []any{tasks.StatusQueued, value.StorageBytes}
	if value.ID > 0 {
		columns = append([]string{enttask.FieldID}, columns...)
		values = append([]any{value.ID}, values...)
	}
	insert := entsql.Dialect(dialect.Postgres).Insert(enttask.Table).
		Columns(columns...).
		Values(values...).
		Returning(metadataColumns...)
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
