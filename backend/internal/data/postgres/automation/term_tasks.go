package automation

import (
	"context"
	"errors"
	"strconv"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"poncis/backend/internal/biz/automation"
	"poncis/backend/internal/biz/tasks"
	"poncis/backend/internal/data/postgres"
	editingdata "poncis/backend/internal/data/postgres/editing"
	entproject "poncis/backend/internal/data/postgres/ent/project"
	enttask "poncis/backend/internal/data/postgres/ent/task"
	tasksdata "poncis/backend/internal/data/postgres/tasks"
	queuedata "poncis/backend/internal/data/queue"
	redisdata "poncis/backend/internal/data/redis"
)

// The terminology receipt detail has no Ent model; its identifiers stay builder
// constants beside the adapters that own it.
type TermTaskRepository struct {
	db      postgres.TxBeginner
	pool    *pgxpool.Pool
	queue   *river.Client[pgx.Tx]
	results *redisdata.TaskResults[automation.TermTask]
}

type termTaskWriter struct {
	*automationWriter
	results *redisdata.TaskResults[automation.TermTask]
}

var _ automation.TermTaskRepository = (*TermTaskRepository)(nil)
var _ automation.TermTaskWriter = (*termTaskWriter)(nil)

func NewTermTaskRepository(pool *pgxpool.Pool, queue *river.Client[pgx.Tx], results *redisdata.TaskResults[automation.TermTask]) (*TermTaskRepository, error) {
	if pool == nil || queue == nil || results == nil {
		return nil, errors.New("term task repository requires database, queue and results")
	}
	return &TermTaskRepository{db: pool, pool: pool, queue: queue, results: results}, nil
}

type termTaskRecord struct {
	ID           int64   `db:"id"`
	ProjectID    int64   `db:"project_id"`
	InitiatedBy  int64   `db:"initiated_by"`
	RetryCount   int     `db:"retry_count"`
	Status       string  `db:"status"`
	StorageBytes int64   `db:"storage_bytes"`
	QueuedAt     int64   `db:"queued_at"`
	StartedAt    *int64  `db:"started_at"`
	FinishedAt   *int64  `db:"finished_at"`
	GroupID      int64   `db:"group_id"`
	Ordinal      int     `db:"ordinal"`
	SkipReason   *string `db:"skip_reason"`
}

func termTaskValue(row termTaskRecord) automation.TermTask {
	value := automation.TermTask{Base: tasks.Base{
		Kind:         tasks.KindTerms,
		ID:           row.ID,
		ProjectID:    row.ProjectID,
		InitiatedBy:  row.InitiatedBy,
		Status:       row.Status,
		RetryCount:   row.RetryCount,
		StorageBytes: row.StorageBytes,
		QueuedAt:     postgres.Time(row.QueuedAt),
		StartedAt:    postgres.TimePointer(row.StartedAt),
		FinishedAt:   postgres.TimePointer(row.FinishedAt),
	},
		GroupID: row.GroupID,
		Ordinal: row.Ordinal}
	if row.SkipReason != nil {
		value.SkippedReason = *row.SkipReason
	}
	return value
}

// termTaskSelector mounts one terminology task with its frozen item and owning
// work run. The task_item owns order and the stable admission skip decision.
func termTaskSelector() *entsql.Selector {
	task := postgres.Table(enttask.Table, "t")
	item := postgres.Table("task_item", "i")
	run := postgres.Table("work_run", "r")
	query := entsql.Dialect(dialect.Postgres).Select().From(task)
	query.Join(item).On(item.C("task_id"), task.C(enttask.FieldID))
	query.Join(run).On(run.C("id"), task.C(enttask.FieldRunID))
	query.AppendSelect(task.C(enttask.FieldID),
		task.C(enttask.FieldStatus), task.C(enttask.FieldStorageBytes),
		task.C(enttask.FieldQueuedAt), task.C(enttask.FieldStartedAt), task.C(enttask.FieldFinishedAt))
	query.AppendSelectAs(item.C("project_id"), "project_id")
	query.AppendSelectAs(run.C("retry_count"), "retry_count")
	query.AppendSelectAs(run.C("initiated_by"), "initiated_by")
	query.AppendSelectAs(run.C("id"), "group_id")
	query.AppendSelect(item.C("ordinal"), item.C("skip_reason"))
	query.Where(entsql.EQ(run.C("kind"), tasks.KindTerms))
	return query
}

func readTermTask(ctx context.Context, db postgres.DBTX, id int64, lock bool) (automation.TermTask, error) {
	query := termTaskSelector().Where(entsql.EQ(postgres.ColumnName("t", enttask.FieldID), id))
	if lock {
		query.ForUpdate(entsql.WithLockTables("t", "i", "r"))
	}
	row, err := postgres.EntOne[termTaskRecord](ctx, db, query)
	if err != nil {
		return automation.TermTask{}, err
	}
	return termTaskValue(row), nil
}

func readTermGroup(ctx context.Context, db postgres.DBTX, id int64, lock bool) (automation.TermTaskGroup, error) {
	type row struct {
		ID           int64  `db:"id"`
		ProjectSetID int64  `db:"project_set_id"`
		InitiatedBy  int64  `db:"initiated_by"`
		Scope        string `db:"scope"`
		Cancelled    bool   `db:"cancelled"`
	}
	run := postgres.Table("work_run", "r")
	query := entsql.Dialect(dialect.Postgres).Select().From(run)
	query.AppendSelect(run.C("id"), run.C("project_set_id"), run.C("initiated_by"), run.C("scope"), run.C("cancelled"))
	query.Where(entsql.And(entsql.EQ(run.C("id"), id), entsql.EQ(run.C("kind"), tasks.KindTerms)))
	if lock {
		query.ForUpdate()
	}
	value, err := postgres.EntOne[row](ctx, db, query)
	if err != nil {
		return automation.TermTaskGroup{}, err
	}
	return automation.TermTaskGroup{ID: value.ID, ProjectSetID: value.ProjectSetID,
		InitiatedBy: value.InitiatedBy, Scope: value.Scope, Cancelled: value.Cancelled}, nil
}

func readTermGroupTasks(ctx context.Context, db postgres.DBTX, groupID int64) ([]automation.TermTask, error) {
	query := termTaskSelector().
		Where(entsql.EQ(postgres.ColumnName("r", "id"), groupID)).
		OrderBy(postgres.ColumnName("i", "ordinal"), postgres.ColumnName("t", enttask.FieldID))
	rows, err := postgres.EntMany[termTaskRecord](ctx, db, query)
	if err != nil {
		return nil, err
	}
	values := make([]automation.TermTask, 0, len(rows))
	for _, row := range rows {
		values = append(values, termTaskValue(row))
	}
	return values, nil
}

func (r *TermTaskRepository) Task(ctx context.Context, id int64) (automation.TermTask, error) {
	value, err := readTermTask(ctx, r.db, id, false)
	if err != nil {
		return value, postgres.StorageError(err)
	}
	return r.attachResult(ctx, value)
}

func (r *TermTaskRepository) Group(ctx context.Context, id int64) (automation.TermTaskGroup, []automation.TermTask, error) {
	value, err := readTermGroup(ctx, r.db, id, false)
	if err != nil {
		return value, nil, postgres.StorageError(err)
	}
	children, err := readTermGroupTasks(ctx, r.db, id)
	if err != nil {
		return value, nil, postgres.StorageError(err)
	}
	for i := range children {
		children[i], err = r.attachResult(ctx, children[i])
		if err != nil {
			return value, nil, err
		}
	}
	return value, children, nil
}

func (r *TermTaskRepository) Within(ctx context.Context, run func(automation.TermTaskWriter) error) error {
	return postgres.StorageError(postgres.InTx(ctx, r.db, func(tx pgx.Tx) error {
		return run(&termTaskWriter{automationWriter: &automationWriter{PageLocks: editingdata.NewPageLocks(tx), tx: tx, queue: r.queue}, results: r.results})
	}))
}

// A session lock survives short transactions and serializes cancelled/retried groups of a work.
// Trying rather than waiting yields the queue slice without occupying a pool slot indefinitely.
func (r *TermTaskRepository) Execution(ctx context.Context, groupID int64, run func(automation.TermTaskRepository) error) error {
	parent, err := readTermGroup(ctx, r.db, groupID, false)
	if err != nil {
		return postgres.StorageError(err)
	}
	connection, err := r.pool.Acquire(ctx)
	if err != nil {
		return postgres.StorageError(err)
	}
	key := "terms-execution:" + strconv.FormatInt(parent.ProjectSetID, 10)
	lock := postgres.Call(postgres.HashTextExtended, key, int64(0))
	locked, err := postgres.Eval[bool](ctx, connection, postgres.Call(postgres.TryAdvisorySessionLock, lock))
	if err != nil {
		closeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = connection.Hijack().Close(closeCtx)
		return postgres.StorageError(err)
	}
	if !locked {
		connection.Release()
		return automation.ErrTermTaskYield
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		unlocked, err := postgres.Eval[bool](cleanup, connection, postgres.Call(postgres.AdvisorySessionUnlock, lock))
		if err != nil || !unlocked {
			_ = connection.Hijack().Close(cleanup)
			return
		}
		connection.Release()
	}()
	return run(&TermTaskRepository{db: connection, pool: r.pool, queue: r.queue, results: r.results})
}

func (w *termTaskWriter) NextID(ctx context.Context) (int64, error) {
	return postgres.NextID(ctx, w.tx)
}

func (w *termTaskWriter) RecordWorkRun(ctx context.Context, record tasks.Record) (int64, error) {
	return tasksdata.Record(ctx, w.tx, record)
}

// CreateTermTask writes the required shared row first, then its matching detail with the same
// identity. Input and context never reach the database; only a stable skip decision is retained.
func (w *termTaskWriter) CreateTermTask(ctx context.Context, value automation.TermTask) error {
	status := value.Status
	if status == "" {
		status = tasks.StatusQueued
	}
	metadata, err := tasksdata.CreateMetadata(ctx, w.tx, tasks.Metadata{
		ID: value.ID, Kind: tasks.KindTerms, ProjectID: value.ProjectID,
		InitiatedBy: value.InitiatedBy, RetryCount: value.RetryCount, Status: status, StorageBytes: value.StorageBytes,
	})
	if err != nil {
		return err
	}
	// Admission may already know the chapter has no saved text. That is a stable
	// success, not an execution, so it closes the shared row before any worker runs.
	switch status {
	case tasks.StatusSucceeded, tasks.StatusFailed, tasks.StatusCancelled:
		if _, err = tasksdata.FinishMetadata(ctx, w.tx, metadata.ID, status, value.StorageBytes); err != nil {
			return err
		}
	}
	project, err := postgres.ORM(w.tx).Project.Query().Where(entproject.IDEQ(value.ProjectID)).
		Select(entproject.FieldName).Only(ctx)
	if err != nil {
		return err
	}
	runStore := tasksdata.NewStore(w.tx)
	if _, err = runStore.CreateItem(ctx, tasks.TaskItem{RunID: value.GroupID, TaskID: metadata.ID, Ordinal: value.Ordinal,
		ProjectID: value.ProjectID, DisplayName: project.Name, SkipReason: value.SkippedReason}); err != nil {
		return err
	}
	return runStore.AttachTask(ctx, metadata.ID, value.GroupID)
}

func (w *termTaskWriter) LockGroup(ctx context.Context, id int64) (automation.TermTaskGroup, error) {
	return readTermGroup(ctx, w.tx, id, true)
}

// LockTermTask follows the same group-then-task lock order as execution and batch control.
func (w *termTaskWriter) LockTermTask(ctx context.Context, id int64) (automation.TermTask, error) {
	item := postgres.Table("task_item", "i")
	query := entsql.Dialect(dialect.Postgres).Select().AppendSelectAs(item.C("run_id"), "group_id").From(item).
		Where(entsql.EQ(item.C("task_id"), id))
	row, err := postgres.EntOne[struct {
		GroupID int64 `db:"group_id"`
	}](ctx, w.tx, query)
	if err != nil {
		return automation.TermTask{}, err
	}
	if _, err = w.LockGroup(ctx, row.GroupID); err != nil {
		return automation.TermTask{}, err
	}
	return readTermTask(ctx, w.tx, id, true)
}

// ClaimTermTask owns the one queued-to-running transition. A redelivery after the
// first claim reports a conflict, so one receipt never starts a second paid call.
func (w *termTaskWriter) ClaimTermTask(ctx context.Context, value automation.TermTask) (automation.TermTask, error) {
	metadata, claimed, err := tasksdata.ClaimMetadata(ctx, w.tx, value.ID)
	if err != nil {
		return automation.TermTask{}, err
	}
	if !claimed {
		return automation.TermTask{}, postgres.ErrConflict("Task is no longer queued")
	}
	metadata.Kind, metadata.ProjectID, metadata.InitiatedBy, metadata.RetryCount = value.Kind, value.ProjectID, value.InitiatedBy, value.RetryCount
	value.Base = metadata
	return value, nil
}

// FinishTermTask stages a disposable result before committing the successful receipt.
// Readers require that receipt, so a rolled-back or cancelled write never exposes the body.
func (w *termTaskWriter) FinishTermTask(ctx context.Context, value automation.TermTask, result *automation.TermExtractionResult, failure string) (bool, error) {
	parent, err := w.LockGroup(ctx, value.GroupID)
	if err != nil {
		return false, err
	}
	if parent.Cancelled {
		return false, nil
	}
	current, err := readTermTask(ctx, w.tx, value.ID, true)
	if err != nil {
		return false, err
	}
	if !current.Metadata().SameIdentity(value.Metadata()) || current.Status != tasks.StatusQueued && current.Status != tasks.StatusRunning {
		return false, nil
	}
	status, skipReason := tasks.StatusFailed, ""
	if result != nil {
		status, skipReason = tasks.StatusSucceeded, failure
		current.Status, current.Result = status, result
		if err = w.results.Store(ctx, current); err != nil {
			return false, termResultError(err)
		}
	}
	closed, err := tasksdata.FinishMetadata(ctx, w.tx, current.ID, status, current.StorageBytes)
	if err != nil || !closed {
		return false, err
	}
	var skip any
	if skipReason != "" {
		skip = skipReason
	}
	update := entsql.Dialect(dialect.Postgres).Update("task_item").
		Set("skip_reason", skip).
		Where(entsql.EQ("task_id", value.ID))
	_, err = postgres.EntExec(ctx, w.tx, update)
	return err == nil, err
}

func (w *termTaskWriter) QueueTermGroup(ctx context.Context, id int64) error {
	if _, err := w.LockGroup(ctx, id); err != nil {
		return err
	}
	// A group may start with an already skipped chapter or resume after earlier
	// chapters completed. Its queue identity must not depend on any one child.
	_, err := w.queue.InsertTx(ctx, w.tx, queuedata.TermTasksArgs{GroupID: id}, &river.InsertOpts{MaxAttempts: 3})
	return err
}

func (w *termTaskWriter) CancelTermTask(ctx context.Context, value automation.TermTask) (automation.TermTask, error) {
	changed, err := postgres.ORM(w.tx).Task.Update().
		Where(enttask.IDEQ(value.ID), enttask.StatusEQ(tasks.StatusRunning)).
		SetStatus(tasks.StatusCancelled).
		Modify(tasksdata.MarkFinished).
		Save(ctx)
	if err != nil {
		return automation.TermTask{}, err
	}
	if changed != 1 {
		return automation.TermTask{}, postgres.ErrConflict("Task is no longer running")
	}
	return readTermTask(ctx, w.tx, value.ID, false)
}

func (w *termTaskWriter) FailTermGroup(ctx context.Context, id int64) error {
	if _, err := w.LockGroup(ctx, id); err != nil {
		return err
	}
	_, err := postgres.ORM(w.tx).Task.Update().
		Where(enttask.RunIDEQ(id),
			enttask.StatusIn(tasks.StatusQueued, tasks.StatusRunning)).
		SetStatus(tasks.StatusFailed).
		Modify(tasksdata.MarkFinished).
		Save(ctx)
	return err
}
