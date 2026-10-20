package data

import (
	"context"
	"errors"
	"path"
	"strconv"
	"strings"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/delivery"
	"poncis/backend/internal/biz/tasks"
	"poncis/backend/internal/data/ent/asset"
	"poncis/backend/internal/data/ent/projectdetail"
	"poncis/backend/internal/data/ent/task"
	"poncis/backend/internal/data/ent/user"
	"poncis/backend/internal/data/postgres"
)

// WithinExportExecution owns the project's format slot across I/O, without holding a transaction.
// A cancelled task may still be finishing a storage call when its successor is admitted.
// Every SQL operation in the callback uses this connection, including detached failure receipts.
func (r *DeliveryRepository) WithinExportExecution(ctx context.Context, id int64, run func(delivery.ExportRepository) error) error {
	connection, err := r.pool.Acquire(ctx)
	if err != nil {
		return storageError(err)
	}
	key := "export-execution:" + strconv.FormatInt(id, 10)
	// Fixed aliases are assigned before any column reference; an unaliased joined table is
	// rewritten to t1/t2 by Ent and would no longer match references built earlier.
	taskRow := entsql.Table(task.Table).As("t")
	taskRow.SetDialect(dialect.Postgres)
	runRow := entsql.Table("work_run").As("r")
	runRow.SetDialect(dialect.Postgres)
	detail := entsql.Table("export_run").As("e")
	detail.SetDialect(dialect.Postgres)
	scope := entsql.Dialect(dialect.Postgres).Select()
	scope.From(taskRow)
	scope.AppendSelect(runRow.C("project_id"))
	scope.AppendSelectAs(detail.C("format"), "format")
	scope.Join(runRow).On(taskRow.C(task.FieldRunID), runRow.C("id"))
	scope.Join(detail).On(detail.C("run_id"), runRow.C("id"))
	scope.Where(entsql.And(
		entsql.EQ(taskRow.C(task.FieldID), id),
		entsql.EQ(runRow.C("kind"), "export"),
	))
	row, err := postgres.EntOne[struct {
		ProjectID int64  `db:"project_id"`
		Format    string `db:"format"`
	}](ctx, connection, scope)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		connection.Release()
		return storageError(err)
	}
	if err == nil {
		key = "export-execution:" + strconv.FormatInt(row.ProjectID, 10) + ":" + row.Format
	}
	lock := entsql.Dialect(dialect.Postgres).Select()
	lock.AppendSelectExprAs(postgres.Call(postgres.TryAdvisorySessionLock,
		postgres.Call(postgres.HashTextExtended, key, int64(0))), "locked")
	result, err := postgres.EntOne[struct {
		Locked bool `db:"locked"`
	}](ctx, connection, lock)
	if err != nil {
		closeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = connection.Hijack().Close(closeCtx)
		return storageError(err)
	}
	if !result.Locked {
		connection.Release()
		return delivery.ErrExportYield
	}
	defer func() {
		unlockCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		unlock := entsql.Dialect(dialect.Postgres).Select()
		unlock.AppendSelectExprAs(postgres.Call(postgres.AdvisorySessionUnlock,
			postgres.Call(postgres.HashTextExtended, key, int64(0))), "unlocked")
		result, unlockErr := postgres.EntOne[struct {
			Unlocked bool `db:"unlocked"`
		}](unlockCtx, connection, unlock)
		if unlockErr != nil || !result.Unlocked {
			// Never return a connection whose session lock state is unknown to the pool.
			_ = connection.Hijack().Close(unlockCtx)
			return
		}
		connection.Release()
	}()
	scoped := &DeliveryRepository{db: connection, pool: r.pool, queue: r.queue}
	return run(scoped)
}

type exportListRow struct {
	ID              int64   `db:"id"`
	StorageBytes    int64   `db:"storage_bytes"`
	ProjectID       int64   `db:"project_id"`
	ScopePageID     *int64  `db:"scope_page_id"`
	Mode            string  `db:"mode"`
	Format          string  `db:"format"`
	Status          string  `db:"status"`
	RetryCount      int     `db:"retry_count"`
	ArtifactAssetID *int64  `db:"artifact_asset_id"`
	CreatedBy       int64   `db:"created_by"`
	QueuedAt        int64   `db:"queued_at"`
	StartedAt       *int64  `db:"started_at"`
	FinishedAt      *int64  `db:"finished_at"`
	ProjectName     string  `db:"project_name"`
	ProjectSetName  string  `db:"project_set_name"`
	CreatedByName   string  `db:"created_by_name"`
	ArtifactName    *string `db:"artifact_name"`
	SizeBytes       *int64  `db:"size_bytes"`
	AssetStatus     *string `db:"asset_status"`
	AccessState     *string `db:"access_state"`
}

// ListExports reads one project after the HTTP entry authorizes that project's files once.
// Common lifecycle columns come from app.tasks; the detail table only supplies format facts.
func (r *DeliveryRepository) ListExports(ctx context.Context, q delivery.ExportListQuery) (biz.PageResult[delivery.ExportListItem], error) {
	// Aliases are fixed at table creation, before the join rewrites an unaliased reference.
	taskRow := entsql.Table(task.Table).As("t")
	taskRow.SetDialect(dialect.Postgres)
	run := entsql.Table("work_run").As("r")
	run.SetDialect(dialect.Postgres)
	item := entsql.Table("task_item").As("i")
	item.SetDialect(dialect.Postgres)
	detail := entsql.Table("export_run").As("e")
	detail.SetDialect(dialect.Postgres)
	chapter := entsql.Table(projectdetail.Table).As("p")
	chapter.SetDialect(dialect.Postgres)
	account := entsql.Table(user.Table).As("u")
	account.SetDialect(dialect.Postgres)
	artifact := entsql.Table(asset.Table).As("a")
	artifact.SetDialect(dialect.Postgres)
	query := entsql.Dialect(dialect.Postgres).Select()
	query.From(taskRow)
	query.AppendSelect(taskRow.C(task.FieldID), taskRow.C(task.FieldStorageBytes))
	query.AppendSelectAs(run.C("project_id"), "project_id")
	query.AppendSelectAs(item.C("page_id"), "scope_page_id")
	query.AppendSelect(detail.C("mode"), detail.C("format"), detail.C("artifact_asset_id"))
	query.AppendSelect(taskRow.C(task.FieldStatus), run.C("retry_count"))
	query.AppendSelectAs(run.C("initiated_by"), "created_by")
	query.AppendSelect(taskRow.C(task.FieldQueuedAt), taskRow.C(task.FieldStartedAt), taskRow.C(task.FieldFinishedAt))
	query.AppendSelectAs(chapter.C(projectdetail.FieldName), "project_name")
	query.AppendSelectAs(chapter.C(projectdetail.FieldCollectionLabel), "project_set_name")
	query.AppendSelectAs(account.C(user.FieldName), "created_by_name")
	query.AppendSelectAs(artifact.C(asset.FieldName), "artifact_name")
	query.AppendSelect(artifact.C(asset.FieldSizeBytes))
	query.AppendSelectAs(artifact.C(asset.FieldStatus), "asset_status")
	query.AppendSelect(artifact.C(asset.FieldAccessState))
	query.Join(run).On(taskRow.C(task.FieldRunID), run.C("id"))
	query.Join(item).On(item.C("task_id"), taskRow.C(task.FieldID))
	query.Join(detail).On(detail.C("run_id"), run.C("id"))
	query.Join(chapter).On(run.C("project_id"), chapter.C(projectdetail.FieldID))
	query.Join(account).On(run.C("initiated_by"), account.C(user.FieldID))
	query.LeftJoin(artifact).OnP(entsql.And(
		entsql.ColumnsEQ(artifact.C(asset.FieldID), detail.C("artifact_asset_id")),
		entsql.ColumnsEQ(artifact.C(asset.FieldProjectID), run.C("project_id")),
	))
	query.Where(entsql.And(
		entsql.EQ(run.C("kind"), "export"),
		entsql.EQ(run.C("project_id"), q.ProjectID),
	))
	if q.Page.After != 0 {
		query.Where(entsql.LT(taskRow.C(task.FieldID), q.Page.After))
	}
	query.OrderBy(entsql.Desc(taskRow.C(task.FieldID)))
	query.Limit(q.Page.Limit + 1)
	rows, err := postgres.EntMany[exportListRow](ctx, r.db, query)
	if err != nil {
		return biz.PageResult[delivery.ExportListItem]{}, storageError(err)
	}
	items := []delivery.ExportListItem{}
	for _, row := range rows {
		items = append(items, delivery.ExportListItem{
			Task: delivery.ExportTask{Base: tasks.Base{
				Kind:         tasks.KindExport,
				ID:           row.ID,
				ProjectID:    row.ProjectID,
				Status:       row.Status,
				RetryCount:   row.RetryCount,
				StorageBytes: row.StorageBytes,
				InitiatedBy:  row.CreatedBy,
				QueuedAt:     postgres.Time(row.QueuedAt),
				StartedAt:    postgres.TimePointer(row.StartedAt),
				FinishedAt:   postgres.TimePointer(row.FinishedAt),
			},
				ScopePageID:     row.ScopePageID,
				Mode:            row.Mode,
				Format:          row.Format,
				ArtifactAssetID: row.ArtifactAssetID},
			ProjectName: row.ProjectName, ProjectSetName: row.ProjectSetName, CreatedByName: row.CreatedByName,
			ArtifactName: row.ArtifactName, SizeBytes: row.SizeBytes,
			Available: row.Status == tasks.StatusSucceeded && row.AssetStatus != nil && *row.AssetStatus == "ready" && row.AccessState != nil && *row.AccessState == "open",
		})
	}
	return biz.FinishPage(items, q.Page, func(item delivery.ExportListItem) int64 { return item.Task.ID }), nil
}

func (w *exportWriter) EnqueueExportCleanup(ctx context.Context, id int64, location delivery.ObjectRef) error {
	_, err := w.queue.InsertTx(ctx, w.tx, ExportCleanupArgs{TaskID: id, Location: location}, &river.InsertOpts{
		MaxAttempts: 10, ScheduledAt: time.Now().UTC().Add(delivery.ExportCleanupDelay),
	})
	return err
}

// RemoveExportArtifact is idempotent; the history keeps its link to an archived asset.
func (w *exportWriter) RemoveExportArtifact(ctx context.Context, task delivery.ExportTask) error {
	if task.ArtifactAssetID == nil {
		return nil
	}
	row, err := postgres.ORM(w.tx).Asset.Query().Where(asset.IDEQ(*task.ArtifactAssetID), asset.ProjectIDEQ(task.ProjectID)).ForUpdate().Only(ctx)
	if err != nil {
		return err
	}
	if row.Status == "archived" {
		return nil
	}
	if err = postgres.ORM(w.tx).Asset.UpdateOneID(row.ID).SetStatus("archived").Exec(ctx); err != nil {
		return err
	}
	return w.EnqueueExportCleanup(ctx, task.ID, assetValue(row).Location)
}

// The caller holds the project lock, so concurrent successful tasks cannot both retain a sixth file.
func (w *exportWriter) pruneExportArtifacts(ctx context.Context, projectID int64) error {
	taskRow := entsql.Table(task.Table).As("t")
	taskRow.SetDialect(dialect.Postgres)
	run := entsql.Table("work_run").As("r")
	run.SetDialect(dialect.Postgres)
	detail := entsql.Table("export_run").As("e")
	detail.SetDialect(dialect.Postgres)
	artifact := entsql.Table(asset.Table).As("a")
	artifact.SetDialect(dialect.Postgres)
	query := entsql.Dialect(dialect.Postgres).Select()
	query.From(taskRow)
	query.AppendSelect(taskRow.C(task.FieldID))
	query.Join(run).On(taskRow.C(task.FieldRunID), run.C("id"))
	query.Join(detail).On(detail.C("run_id"), run.C("id"))
	query.Join(artifact).OnP(entsql.And(
		entsql.ColumnsEQ(artifact.C(asset.FieldID), detail.C("artifact_asset_id")),
		entsql.ColumnsEQ(artifact.C(asset.FieldProjectID), run.C("project_id")),
	))
	query.Where(entsql.And(
		entsql.EQ(run.C("kind"), "export"),
		entsql.EQ(run.C("project_id"), projectID),
		entsql.EQ(taskRow.C(task.FieldStatus), tasks.StatusSucceeded),
		entsql.EQ(artifact.C(asset.FieldStatus), "ready"),
	))
	query.OrderBy(entsql.Desc(taskRow.C(task.FieldQueuedAt)), entsql.Desc(taskRow.C(task.FieldID)))
	query.Offset(delivery.ExportArtifactLimit)
	rows, err := postgres.EntMany[struct {
		ID int64 `db:"id"`
	}](ctx, w.tx, query)
	if err != nil {
		return err
	}
	for _, row := range rows {
		record, err := readExportRecord(ctx, w.tx, row.ID, true)
		if err != nil {
			return err
		}
		if err := w.RemoveExportArtifact(ctx, record.Task); err != nil {
			return err
		}
	}
	return nil
}

// Malformed cleanup inputs never reach storage.
func validExportCleanupLocation(location delivery.ObjectRef) bool {
	value := location.Path
	return value != "" && value != "." && value != ".." && !path.IsAbs(value) &&
		!strings.HasPrefix(value, "../") && !strings.ContainsAny(value, "\\\x00") && path.Clean(value) == value
}
