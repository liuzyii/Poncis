package data

import (
	"context"
	"errors"
	"path"
	"strconv"
	"strings"
	"time"

	entsql "entgo.io/ent/dialect/sql"
	"github.com/jackc/pgx/v5"

	"github.com/riverqueue/river"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/delivery"
	"poncis/backend/internal/data/ent/asset"
	"poncis/backend/internal/data/ent/exporttask"
	"poncis/backend/internal/data/ent/projectdetail"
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
	var projectID int64
	var format string
	err = connection.QueryRow(ctx, `SELECT project_id,format FROM export_tasks WHERE id=$1`, id).Scan(&projectID, &format)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		connection.Release()
		return storageError(err)
	}
	if err == nil {
		key = "export-execution:" + strconv.FormatInt(projectID, 10) + ":" + format
	}
	if _, err = connection.Exec(ctx, `SELECT pg_advisory_lock(hashtextextended($1,0))`, key); err != nil {
		// A cancelled lock request can have acquired the lock before losing its response.
		closeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = connection.Hijack().Close(closeCtx)
		return storageError(err)
	}
	defer func() {
		unlockCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		var unlocked bool
		err := connection.QueryRow(unlockCtx, `SELECT pg_advisory_unlock(hashtextextended($1,0))`, key).Scan(&unlocked)
		if err != nil || !unlocked {
			_ = connection.Hijack().Close(unlockCtx)
			return
		}
		connection.Release()
	}()
	scoped := &DeliveryRepository{db: connection, pool: r.pool, queue: r.queue}
	return run(scoped)
}

type exportListRow struct {
	ID              int64     `db:"id"`
	ProjectID       int64     `db:"project_id"`
	TargetID        int64     `db:"target_id"`
	ScopeFileID     *int64    `db:"scope_file_id"`
	Mode            string    `db:"mode"`
	Format          string    `db:"format"`
	Status          string    `db:"status"`
	ArtifactAssetID *int64    `db:"artifact_asset_id"`
	CreatedBy       int64     `db:"created_by"`
	Error           *string   `db:"error"`
	RequestKey      string    `db:"request_key"`
	CreatedAt       time.Time `db:"created_at"`
	ProjectName     string    `db:"project_name"`
	ProjectSetName  string    `db:"project_set_name"`
	CreatedByName   string    `db:"created_by_name"`
	ArtifactName    *string   `db:"artifact_name"`
	SizeBytes       *int64    `db:"size_bytes"`
	AssetStatus     *string   `db:"asset_status"`
	AccessState     *string   `db:"access_state"`
}

// ListExports reads one project after the HTTP entry authorizes that project's files once.
func (r *DeliveryRepository) ListExports(ctx context.Context, q delivery.ExportListQuery) (biz.PageResult[delivery.ExportListItem], error) {
	projectRow := entsql.Table(projectdetail.Table)
	creator := entsql.Table(user.Table)
	artifact := entsql.Table(asset.Table)
	query := postgres.EntSelect(exporttask.Table)
	query.Join(projectRow).On(projectRow.C(projectdetail.FieldID), query.C(exporttask.FieldProjectID))
	query.Join(creator).On(creator.C(user.FieldID), query.C(exporttask.FieldCreatedBy))
	query.LeftJoin(artifact).OnP(entsql.And(
		entsql.ColumnsEQ(artifact.C(asset.FieldID), query.C(exporttask.FieldArtifactAssetID)),
		entsql.ColumnsEQ(artifact.C(asset.FieldProjectID), query.C(exporttask.FieldProjectID)),
	))
	columns := query.Columns(exporttask.FieldID, exporttask.FieldProjectID, exporttask.FieldTargetID,
		exporttask.FieldScopeFileID, exporttask.FieldMode, exporttask.FieldFormat, exporttask.FieldStatus,
		exporttask.FieldArtifactAssetID, exporttask.FieldCreatedBy, exporttask.FieldError,
		exporttask.FieldRequestKey, exporttask.FieldCreatedAt)
	columns = append(columns,
		entsql.As(projectRow.C(projectdetail.FieldName), "project_name"),
		entsql.As(projectRow.C(projectdetail.FieldCollectionLabel), "project_set_name"),
		entsql.As(creator.C(user.FieldName), "created_by_name"),
		entsql.As(artifact.C(asset.FieldName), "artifact_name"),
		artifact.C(asset.FieldSizeBytes),
		entsql.As(artifact.C(asset.FieldStatus), "asset_status"), artifact.C(asset.FieldAccessState))
	query.Select(columns...).Where(entsql.EQ(query.C(exporttask.FieldProjectID), q.ProjectID))
	if q.Page.After != 0 {
		query.Where(entsql.LT(query.C(exporttask.FieldID), q.Page.After))
	}
	query.OrderBy(entsql.Desc(query.C(exporttask.FieldID))).Limit(q.Page.Limit + 1)
	rows, err := postgres.EntMany[exportListRow](ctx, r.db, query)
	if err != nil {
		return biz.PageResult[delivery.ExportListItem]{}, storageError(err)
	}
	items := []delivery.ExportListItem{}
	for _, row := range rows {
		items = append(items, delivery.ExportListItem{
			Task: delivery.ExportTask{ID: row.ID, ProjectID: row.ProjectID, TargetID: row.TargetID,
				ScopeFileID: row.ScopeFileID, Mode: row.Mode, Format: row.Format, Status: row.Status,
				ArtifactAssetID: row.ArtifactAssetID, CreatedBy: row.CreatedBy, Error: row.Error,
				RequestKey: row.RequestKey, CreatedAt: row.CreatedAt},
			ProjectName: row.ProjectName, ProjectSetName: row.ProjectSetName, CreatedByName: row.CreatedByName,
			ArtifactName: row.ArtifactName, SizeBytes: row.SizeBytes,
			Available: row.Status == "succeeded" && row.AssetStatus != nil && *row.AssetStatus == "ready" && row.AccessState != nil && *row.AccessState == "open",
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
	artifact := entsql.Table(asset.Table)
	query := postgres.EntSelect(exporttask.Table)
	query.Join(artifact).OnP(entsql.And(
		entsql.ColumnsEQ(artifact.C(asset.FieldID), query.C(exporttask.FieldArtifactAssetID)),
		entsql.ColumnsEQ(artifact.C(asset.FieldProjectID), query.C(exporttask.FieldProjectID)),
	))
	query.Select(query.C(exporttask.FieldID)).Where(entsql.And(
		entsql.EQ(query.C(exporttask.FieldProjectID), projectID),
		entsql.EQ(query.C(exporttask.FieldStatus), "succeeded"), entsql.EQ(artifact.C(asset.FieldStatus), "ready"),
	)).OrderBy(entsql.Desc(query.C(exporttask.FieldCreatedAt)), entsql.Desc(query.C(exporttask.FieldID))).Offset(delivery.ExportArtifactLimit)
	type taskIDRow struct {
		ID int64 `db:"id"`
	}
	rows, err := postgres.EntMany[taskIDRow](ctx, w.tx, query)
	if err != nil {
		return err
	}
	for _, retired := range rows {
		row, err := postgres.ORM(w.tx).ExportTask.Query().Where(exporttask.IDEQ(retired.ID)).ForUpdate().Only(ctx)
		if err != nil {
			return err
		}
		record, err := exportValue(row)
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
