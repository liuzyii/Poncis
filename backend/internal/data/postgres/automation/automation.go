package automation

import (
	"context"
	"errors"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"poncis/backend/internal/biz/automation"
	"poncis/backend/internal/biz/delivery"
	"poncis/backend/internal/biz/editing"
	"poncis/backend/internal/biz/tasks"
	"poncis/backend/internal/data/postgres"
	deliverydata "poncis/backend/internal/data/postgres/delivery"
	editingdata "poncis/backend/internal/data/postgres/editing"
	"poncis/backend/internal/data/postgres/ent/page"
	"poncis/backend/internal/data/postgres/ent/task"
)

type AutomationRepository struct {
	db    *pgxpool.Pool
	queue *river.Client[pgx.Tx]
}

type automationWriter struct {
	*editingdata.PageLocks
	tx    pgx.Tx
	queue *river.Client[pgx.Tx]
}

var _ automation.Repository = (*AutomationRepository)(nil)
var _ automation.TermExtractionRepository = (*AutomationRepository)(nil)

var _ automation.Writer = (*automationWriter)(nil)

// NewAutomationRepository owns the pool and the job queue the admitted work is enqueued on.
func NewAutomationRepository(db *pgxpool.Pool, queue *river.Client[pgx.Tx]) (*AutomationRepository, error) {
	if db == nil {
		return nil, errors.New("automation repository requires a database pool")
	}
	if queue == nil {
		return nil, errors.New("automation repository requires a job queue")
	}
	return &AutomationRepository{db: db, queue: queue}, nil
}

// readPrefillTask assembles one page prefill task from the generic task, its
// frozen item and the owning work run. The workflow never copies these fields.
func readPrefillTask(ctx context.Context, db postgres.DBTX, id int64, lock bool) (automation.PrefillTask, error) {
	taskTable := entsql.Table(task.Table).As("t")
	item := entsql.Table("task_item").As("i")
	run := entsql.Table("work_run").As("r")
	query := entsql.Dialect(dialect.Postgres).Select().
		From(taskTable).
		Join(item).OnP(entsql.ColumnsEQ(item.C("task_id"), taskTable.C(task.FieldID))).
		Join(run).OnP(entsql.ColumnsEQ(run.C("id"), taskTable.C(task.FieldRunID)))
	query.AppendSelect(taskTable.C(task.FieldID),
		taskTable.C(task.FieldStatus), taskTable.C(task.FieldStorageBytes),
		taskTable.C(task.FieldQueuedAt), taskTable.C(task.FieldStartedAt), taskTable.C(task.FieldFinishedAt))
	query.AppendSelect(item.C("page_id"))
	query.AppendSelectAs(run.C("project_id"), "project_id")
	query.AppendSelectAs(run.C("retry_count"), "retry_count")
	query.AppendSelectAs(run.C("initiated_by"), "initiated_by")
	query.AppendSelectAs(run.C("scope"), "scope")
	query.Where(entsql.EQ(taskTable.C(task.FieldID), id))
	query.Where(entsql.EQ(run.C("kind"), tasks.KindPrefill))
	if lock {
		// Run and target identity are immutable after admission. Lock only the
		// execution row so group controls can retain their parent -> task order.
		query.ForUpdate(entsql.WithLockTables("t"))
	}
	row, err := postgres.EntOne[struct {
		ID           int64  `db:"id"`
		ProjectID    int64  `db:"project_id"`
		PageID       int64  `db:"page_id"`
		InitiatedBy  int64  `db:"initiated_by"`
		Status       string `db:"status"`
		RetryCount   int    `db:"retry_count"`
		StorageBytes int64  `db:"storage_bytes"`
		QueuedAt     int64  `db:"queued_at"`
		StartedAt    *int64 `db:"started_at"`
		FinishedAt   *int64 `db:"finished_at"`
		Scope        string `db:"scope"`
	}](ctx, db, query)
	if err != nil {
		return automation.PrefillTask{}, err
	}
	return automation.PrefillTask{Base: tasks.Base{
		Kind: tasks.KindPrefill, ID: row.ID, ProjectID: row.ProjectID, InitiatedBy: row.InitiatedBy,
		Status: row.Status, RetryCount: row.RetryCount, StorageBytes: row.StorageBytes,
		QueuedAt: postgres.Time(row.QueuedAt), StartedAt: postgres.TimePointer(row.StartedAt),
		FinishedAt: postgres.TimePointer(row.FinishedAt)}, PageID: row.PageID, Scope: row.Scope}, nil
}

// readAnalysisTask assembles one page analysis task from the generic task, its
// frozen item, the owning run and the analysis mode detail.
func readAnalysisTask(ctx context.Context, db postgres.DBTX, id int64, lock bool) (automation.AnalysisTask, error) {
	taskTable := entsql.Table(task.Table).As("t")
	item := entsql.Table("task_item").As("i")
	run := entsql.Table("work_run").As("r")
	detail := entsql.Table("analysis_run").As("a")
	query := entsql.Dialect(dialect.Postgres).Select().
		From(taskTable).
		Join(item).OnP(entsql.ColumnsEQ(item.C("task_id"), taskTable.C(task.FieldID))).
		Join(run).OnP(entsql.ColumnsEQ(run.C("id"), taskTable.C(task.FieldRunID))).
		LeftJoin(detail).OnP(entsql.ColumnsEQ(detail.C("run_id"), run.C("id")))
	query.AppendSelect(taskTable.C(task.FieldID),
		taskTable.C(task.FieldStatus), taskTable.C(task.FieldStorageBytes),
		taskTable.C(task.FieldQueuedAt), taskTable.C(task.FieldStartedAt), taskTable.C(task.FieldFinishedAt))
	query.AppendSelect(item.C("page_id"))
	query.AppendSelectAs(run.C("project_id"), "project_id")
	query.AppendSelectAs(run.C("retry_count"), "retry_count")
	query.AppendSelectAs(run.C("initiated_by"), "initiated_by")
	query.AppendSelectAs(run.C("scope"), "scope")
	query.AppendSelectExprAs(postgres.Call(postgres.Coalesce, postgres.Column(detail.C("mode")), ""), "mode")
	query.Where(entsql.EQ(taskTable.C(task.FieldID), id))
	query.Where(entsql.EQ(run.C("kind"), tasks.KindAnalysis))
	if lock {
		query.ForUpdate(entsql.WithLockTables("t"))
	}
	row, err := postgres.EntOne[struct {
		ID           int64  `db:"id"`
		ProjectID    int64  `db:"project_id"`
		PageID       int64  `db:"page_id"`
		InitiatedBy  int64  `db:"initiated_by"`
		Status       string `db:"status"`
		RetryCount   int    `db:"retry_count"`
		StorageBytes int64  `db:"storage_bytes"`
		QueuedAt     int64  `db:"queued_at"`
		StartedAt    *int64 `db:"started_at"`
		FinishedAt   *int64 `db:"finished_at"`
		Scope        string `db:"scope"`
		Mode         string `db:"mode"`
	}](ctx, db, query)
	if err != nil {
		return automation.AnalysisTask{}, err
	}
	return automation.AnalysisTask{Base: tasks.Base{
		Kind: tasks.KindAnalysis, ID: row.ID, ProjectID: row.ProjectID, InitiatedBy: row.InitiatedBy,
		Status: row.Status, RetryCount: row.RetryCount, StorageBytes: row.StorageBytes,
		QueuedAt: postgres.Time(row.QueuedAt), StartedAt: postgres.TimePointer(row.StartedAt),
		FinishedAt: postgres.TimePointer(row.FinishedAt)}, PageID: row.PageID, Scope: row.Scope, Mode: row.Mode}, nil
}

// Asset reads one asset for a task's own state check.
func (r *AutomationRepository) Asset(ctx context.Context, id int64) (delivery.Asset, error) {
	value, err := deliverydata.ReadAsset(ctx, r.db, id)
	return value, postgres.StorageError(err)
}

// File reads one node of the editing tree.
func (r *AutomationRepository) Page(ctx context.Context, id int64) (editing.Page, error) {
	row, err := postgres.ORM(r.db).Page.Query().Where(page.IDEQ(id)).Only(ctx)
	if err != nil {
		return editing.Page{}, postgres.StorageError(err)
	}
	return editingdata.PageValue(row), nil
}

// Task reads one admitted prefill task.
func (r *AutomationRepository) Task(ctx context.Context, id int64) (automation.PrefillTask, error) {
	value, err := readPrefillTask(ctx, r.db, id, false)
	return value, postgres.StorageError(err)
}

// Analysis reads one admitted analysis task.
func (r *AutomationRepository) Analysis(ctx context.Context, id int64) (automation.AnalysisTask, error) {
	value, err := readAnalysisTask(ctx, r.db, id, false)
	return value, postgres.StorageError(err)
}

// Within keeps task records and queue admission in one transaction. Task ownership is explicit
// in the admitted records; this writer has no document editor or implicit editing actor.
func (r *AutomationRepository) Within(ctx context.Context, run func(automation.Writer) error) error {
	return postgres.StorageError(postgres.InTx(ctx, r.db, func(tx pgx.Tx) error {
		return run(&automationWriter{PageLocks: editingdata.NewPageLocks(tx), tx: tx, queue: r.queue})
	}))
}

// WithinExtraction applies human-reviewed terms with explicit attribution in one transaction.
func (r *AutomationRepository) WithinExtraction(ctx context.Context, actorID int64, run func(automation.ExtractionWriter) error) error {
	return postgres.StorageError(postgres.InTx(ctx, r.db, func(tx pgx.Tx) error {
		return run(&termReviewWriter{PageLocks: editingdata.NewPageLocks(tx), tx: tx, actorID: actorID})
	}))
}

func (w *automationWriter) Notify(ctx context.Context, projectID, objectID int64, kind string) error {
	return postgres.Notify(ctx, w.tx, projectID, objectID, kind)
}
