package delivery

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"strconv"
	"strings"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/delivery"
	"poncis/backend/internal/biz/tasks"
	"poncis/backend/internal/data/postgres"
	entmodel "poncis/backend/internal/data/postgres/ent"
	"poncis/backend/internal/data/postgres/ent/asset"
	"poncis/backend/internal/data/postgres/ent/currentproof"
	"poncis/backend/internal/data/postgres/ent/currenttranslation"
	"poncis/backend/internal/data/postgres/ent/exportrun"
	"poncis/backend/internal/data/postgres/ent/page"
	"poncis/backend/internal/data/postgres/ent/project"
	"poncis/backend/internal/data/postgres/ent/projectdetail"
	"poncis/backend/internal/data/postgres/ent/sourcedetail"
	"poncis/backend/internal/data/postgres/ent/task"
	tasksdata "poncis/backend/internal/data/postgres/tasks"
	queuedata "poncis/backend/internal/data/queue"
)

type DeliveryRepository struct {
	db    postgres.TxBeginner
	pool  *pgxpool.Pool
	queue *river.Client[pgx.Tx]
}
type assetWriter struct{ tx pgx.Tx }
type exportWriter struct {
	*assetWriter
	queue *river.Client[pgx.Tx]
}

var _ delivery.AssetRepository = (*DeliveryRepository)(nil)
var _ delivery.ExportRepository = (*DeliveryRepository)(nil)
var _ delivery.AssetWriter = (*assetWriter)(nil)
var _ delivery.ExportWriter = (*exportWriter)(nil)

// NewDeliveryRepository owns the pool and the job queue the export commands enqueue into.
func NewDeliveryRepository(db *pgxpool.Pool, queue *river.Client[pgx.Tx]) (*DeliveryRepository, error) {
	if db == nil {
		return nil, errors.New("delivery repository requires a database pool")
	}
	if queue == nil {
		return nil, errors.New("delivery repository requires a job queue")
	}
	return &DeliveryRepository{db: db, pool: db, queue: queue}, nil
}

// assetValue projects the stored asset; nullable columns keep their absence and the storage
// reference contains only the path relative to the configured storage root.
func assetValue(row *entmodel.Asset) delivery.Asset {
	return delivery.Asset{
		ID:           row.ID,
		ProjectID:    row.ProjectID,
		Purpose:      row.Purpose,
		Name:         row.Name,
		Location:     delivery.ObjectRef{Path: row.Path},
		SizeBytes:    row.SizeBytes,
		ContentType:  row.ContentType,
		Checksum:     row.Checksum,
		Status:       row.Status,
		AccessState:  row.AccessState,
		OperationKey: row.OperationKey,
	}
}

// readExportRecord reads the shared execution row and its export detail as one record.
// Lifecycle columns live only in app.tasks, so the detail table never duplicates them.
func readExportRecord(ctx context.Context, db postgres.DBTX, id int64, lock bool) (delivery.ExportRecord, error) {
	taskRow := entsql.Table(task.Table).As("t")
	taskRow.SetDialect(dialect.Postgres)
	item := entsql.Table("task_item").As("i")
	item.SetDialect(dialect.Postgres)
	run := entsql.Table("work_run").As("r")
	run.SetDialect(dialect.Postgres)
	detail := entsql.Table("export_run").As("e")
	detail.SetDialect(dialect.Postgres)
	query := entsql.Dialect(dialect.Postgres).Select().From(taskRow)
	query.Join(item).OnP(entsql.ColumnsEQ(item.C("task_id"), taskRow.C(task.FieldID)))
	query.Join(run).OnP(entsql.ColumnsEQ(run.C("id"), taskRow.C(task.FieldRunID)))
	query.Join(detail).OnP(entsql.ColumnsEQ(detail.C("run_id"), run.C("id")))
	query.AppendSelect(taskRow.C(task.FieldID),
		taskRow.C(task.FieldStatus), taskRow.C(task.FieldStorageBytes),
		taskRow.C(task.FieldQueuedAt), taskRow.C(task.FieldStartedAt), taskRow.C(task.FieldFinishedAt))
	query.AppendSelectAs(run.C("project_id"), "project_id")
	query.AppendSelectAs(run.C("initiated_by"), "initiated_by")
	query.AppendSelectAs(run.C("retry_count"), "retry_count")
	query.AppendSelect(item.C("page_id"))
	query.AppendSelect(detail.C("mode"), detail.C("format"), detail.C("output_path"), detail.C("artifact_asset_id"))
	query.Where(entsql.And(entsql.EQ(taskRow.C(task.FieldID), id), entsql.EQ(run.C("kind"), tasks.KindExport)))
	if lock {
		// The execution row serializes artifact publication and cancellation;
		// immutable run/target joins do not need parent locks in reverse order.
		query.ForUpdate(entsql.WithLockTables("t"))
	}
	row, err := postgres.EntOne[struct {
		ID              int64  `db:"id"`
		ProjectID       int64  `db:"project_id"`
		InitiatedBy     int64  `db:"initiated_by"`
		RetryCount      int    `db:"retry_count"`
		Status          string `db:"status"`
		StorageBytes    int64  `db:"storage_bytes"`
		QueuedAt        int64  `db:"queued_at"`
		StartedAt       *int64 `db:"started_at"`
		FinishedAt      *int64 `db:"finished_at"`
		ScopePageID     *int64 `db:"page_id"`
		Mode            string `db:"mode"`
		Format          string `db:"format"`
		OutputPath      string `db:"output_path"`
		ArtifactAssetID *int64 `db:"artifact_asset_id"`
	}](ctx, db, query)
	if err != nil {
		return delivery.ExportRecord{}, err
	}
	record := delivery.ExportRecord{Task: delivery.ExportTask{Base: tasks.Base{
		Kind: tasks.KindExport, ID: row.ID, ProjectID: row.ProjectID, InitiatedBy: row.InitiatedBy,
		RetryCount: row.RetryCount, Status: row.Status, StorageBytes: row.StorageBytes,
		QueuedAt: postgres.Time(row.QueuedAt), StartedAt: postgres.TimePointer(row.StartedAt),
		FinishedAt: postgres.TimePointer(row.FinishedAt)},
		ScopePageID: row.ScopePageID, Mode: row.Mode, Format: row.Format, ArtifactAssetID: row.ArtifactAssetID}}
	record.Output = delivery.ObjectRef{Path: row.OutputPath}
	return record, nil
}

// Asset reads one asset without locking it.
func (r *DeliveryRepository) Asset(ctx context.Context, id int64) (delivery.Asset, error) {
	value, err := ReadAsset(ctx, r.db, id)
	return value, postgres.StorageError(err)
}

// WithinAssets owns one asset transaction with the shared helpers: one commit,
// and a rollback with timeout on error or panic.
func (r *DeliveryRepository) WithinAssets(ctx context.Context, actorID int64, run func(delivery.AssetWriter) error) error {
	return postgres.StorageError(postgres.InTx(ctx, r.db, func(tx pgx.Tx) error {
		return run(&assetWriter{tx: tx})
	}))
}

// MarkUploadFailed downgrades a pending upload; an object that is already ready is never touched.
func (r *DeliveryRepository) MarkUploadFailed(ctx context.Context, id int64) error {
	err := postgres.ORM(r.db).Asset.Update().
		Where(asset.IDEQ(id), asset.StatusEQ("pending")).
		SetStatus("unavailable").
		Exec(ctx)
	return postgres.StorageError(err)
}

// Asset holds the original's access state until the enclosing export commits. A concurrent
// block or archival must finish before this read, or wait for the export's final receipt.
func (w *assetWriter) Asset(ctx context.Context, id int64) (delivery.Asset, error) {
	row, err := postgres.ORM(w.tx).Asset.Query().Where(asset.IDEQ(id)).ForShare().Only(ctx)
	if err != nil {
		return delivery.Asset{}, err
	}
	return assetValue(row), nil
}

func ReadAsset(ctx context.Context, db postgres.DBTX, id int64) (delivery.Asset, error) {
	row, err := postgres.ORM(db).Asset.Query().Where(asset.IDEQ(id)).Only(ctx)
	if err != nil {
		return delivery.Asset{}, err
	}
	return assetValue(row), nil
}

// LockAsset reads one asset for update.
func (w *assetWriter) LockAsset(ctx context.Context, id int64) (delivery.Asset, error) {
	row, err := postgres.ORM(w.tx).Asset.Query().Where(asset.IDEQ(id)).ForUpdate().Only(ctx)
	if err != nil {
		return delivery.Asset{}, err
	}
	return assetValue(row), nil
}

// FindUpload serializes the idempotency key inside the caller's transaction before looking the
// previous upload up, so two concurrent retries cannot both create a row.
func (w *assetWriter) FindUpload(ctx context.Context, projectID int64, key string) (delivery.Asset, bool, error) {
	if err := postgres.AdvisoryLock(ctx, w.tx, "upload:"+strconv.FormatInt(projectID, 10)+":"+key); err != nil {
		return delivery.Asset{}, false, err
	}
	row, err := postgres.ORM(w.tx).Asset.Query().
		Where(asset.ProjectIDEQ(projectID), asset.OperationKeyEQ(key)).
		ForUpdate().
		Only(ctx)
	if err != nil {
		if entmodel.IsNotFound(err) {
			return delivery.Asset{}, false, nil
		}
		return delivery.Asset{}, false, err
	}
	return assetValue(row), true, nil
}

// UploadAdmission reads intake facts under the project lock before any external storage write.
func (w *assetWriter) UploadAdmission(ctx context.Context, in delivery.UploadInput) (delivery.UploadAdmission, error) {
	var state delivery.UploadAdmission
	client := postgres.ORM(w.tx)
	projectTable := entsql.Table(project.Table).As("p")
	projectTable.SetDialect(dialect.Postgres)
	locked := entsql.Dialect(dialect.Postgres).Select(projectTable.C(project.FieldStatus))
	locked.From(projectTable)
	locked.Where(entsql.EQ(projectTable.C(project.FieldID), in.ProjectID))
	locked.For(entsql.LockNoKeyUpdate)
	projectRow, err := postgres.EntOne[struct {
		Status string `db:"status"`
	}](ctx, w.tx, locked)
	if err != nil {
		return state, err
	}
	state.ProjectArchived = projectRow.Status == "archived"
	if in.ExcludePageID != nil {
		excluded, err := client.Page.Query().
			Where(page.IDEQ(*in.ExcludePageID), page.ProjectIDEQ(in.ProjectID)).
			Select(page.FieldKind).
			Only(ctx)
		if err != nil {
			return state, err
		}
		state.PageKind = excluded.Kind
	}
	taken := client.Page.Query().Where(page.ProjectIDEQ(in.ProjectID), page.NameEQ(in.Name))
	if in.ExcludePageID != nil {
		taken = taken.Where(page.IDNEQ(*in.ExcludePageID))
	}
	if state.NameTaken, err = taken.Exist(ctx); err != nil {
		return state, err
	}
	if in.ExcludePageID == nil && (in.Kind == "image" || in.Kind == "text") {
		if state.PageCount, err = client.Page.Query().
			Where(page.ProjectIDEQ(in.ProjectID), page.KindIn("image", "text")).
			Count(ctx); err != nil {
			return state, err
		}
	}
	return state, nil
}

// CreateUpload writes one pending asset. The unique relative path and short extension
// belong here; access state and status are database defaults.
func (w *assetWriter) CreateUpload(ctx context.Context, in delivery.UploadInput, purpose string, key string, options delivery.AssetOptions) (delivery.Asset, error) {
	client := postgres.ORM(w.tx)
	id, err := postgres.NextID(ctx, w.tx)
	if err != nil {
		return delivery.Asset{}, err
	}
	// The stored path carries a short lower-case extension so downloads keep a familiar suffix.
	ext := strings.ToLower(filepath.Ext(in.Name))
	if len(ext) > 12 {
		ext = ""
	}
	location := delivery.NewObjectRef(options.FilePrefix, ext)
	// The database owns access_state; only the storage facts are written here.
	row, err := client.Asset.Create().
		SetID(id).
		SetProjectID(in.ProjectID).
		SetPurpose(purpose).
		SetName(in.Name).
		SetPath(location.Path).
		SetSizeBytes(in.Size).
		SetContentType(in.ContentType).
		SetChecksum(in.Checksum).
		SetStatus("pending").
		SetOperationKey(key).
		Save(ctx)
	if err != nil {
		return delivery.Asset{}, err
	}
	row, err = client.Asset.Query().Where(asset.IDEQ(row.ID)).Only(ctx)
	if err != nil {
		return delivery.Asset{}, err
	}
	return assetValue(row), nil
}

// StoreAsset writes only the mutable storage facts of an asset: status, access, size,
// content type and checksum. Owner, name, path and purpose are never touched here, and
// a nil storage pointer skips its column.
func (w *assetWriter) StoreAsset(ctx context.Context, value delivery.Asset) (delivery.Asset, error) {
	client := postgres.ORM(w.tx)
	update := client.Asset.UpdateOneID(value.ID).
		SetStatus(value.Status).
		SetAccessState(value.AccessState)
	if value.SizeBytes != nil {
		update = update.SetSizeBytes(*value.SizeBytes)
	}
	if value.ContentType != nil {
		update = update.SetContentType(*value.ContentType)
	}
	if value.Checksum != nil {
		update = update.SetChecksum(*value.Checksum)
	}
	row, err := update.Save(ctx)
	if err != nil {
		return delivery.Asset{}, err
	}
	return assetValue(row), nil
}

// Notify publishes one asset notification inside this transaction.
func (w *assetWriter) Notify(ctx context.Context, projectID int64, objectID int64, kind string) error {
	return postgres.Notify(ctx, w.tx, projectID, objectID, kind)
}

// Export reads task metadata and its durable output binding, without retained business content.
func (r *DeliveryRepository) Export(ctx context.Context, id int64) (delivery.ExportRecord, error) {
	record, err := readExportRecord(ctx, r.db, id, false)
	return record, postgres.StorageError(err)
}

// WithinExport owns one export transaction, including the queue the task is enqueued on.
func (r *DeliveryRepository) WithinExport(ctx context.Context, actorID int64, run func(delivery.ExportWriter) error) error {
	return postgres.StorageError(postgres.InTx(ctx, r.db, func(tx pgx.Tx) error {
		return run(&exportWriter{assetWriter: &assetWriter{tx: tx}, queue: r.queue})
	}))
}

// ClaimExport moves one queued task to running, but never re-runs a terminal task.
func (r *DeliveryRepository) ClaimExport(ctx context.Context, id int64) (delivery.ExportRecord, bool, error) {
	var record delivery.ExportRecord
	claimed := false
	interrupted := false
	err := postgres.InTx(ctx, r.db, func(tx pgx.Tx) error {
		var err error
		record, err = readExportRecord(ctx, tx, id, true)
		if err != nil {
			return err
		}
		writer := &exportWriter{assetWriter: &assetWriter{tx: tx}, queue: r.queue}
		if record.Task.Status == tasks.StatusRunning {
			// An interrupted one-shot execution is failed, never silently rebuilt with newer content.
			if _, err = tasksdata.FinishMetadata(ctx, tx, id, tasks.StatusFailed, 0); err != nil {
				return err
			}
			if err = writer.EnqueueExportCleanup(ctx, id, record.Output); err != nil {
				return err
			}
			interrupted = true
			return nil
		}
		if record.Task.Status != tasks.StatusQueued {
			return nil
		}
		metadata, changed, err := tasksdata.ClaimMetadata(ctx, tx, id)
		if err != nil || !changed {
			return err
		}
		input := delivery.ExportInput{ScopePageID: record.Task.ScopePageID, Mode: record.Task.Mode, Format: record.Task.Format}
		snapshot, err := writer.exportSnapshot(ctx, record.Task.ProjectID, input)
		if err != nil {
			return err
		}
		snapshot.ID = id
		if metadata.StartedAt != nil {
			snapshot.CreatedAt = *metadata.StartedAt
		}
		record.Snapshot = snapshot
		metadata.Kind, metadata.ProjectID, metadata.InitiatedBy, metadata.RetryCount = tasks.KindExport, record.Task.ProjectID, record.Task.InitiatedBy, record.Task.RetryCount
		record.Task.Base = metadata
		claimed = true
		return nil
	})
	if err == nil && interrupted {
		slog.WarnContext(ctx, "interrupted export closed", "task_id", id)
	}
	return record, claimed, postgres.StorageError(err)
}

// FailExport records one failure without ever overwriting a terminal task.
func (r *DeliveryRepository) FailExport(ctx context.Context, id int64, code string, location delivery.ObjectRef) error {
	return postgres.StorageError(postgres.InTx(ctx, r.db, func(tx pgx.Tx) error {
		writer := &exportWriter{assetWriter: &assetWriter{tx: tx}, queue: r.queue}
		record, err := readExportRecord(ctx, tx, id, true)
		if err != nil && !postgres.NoRows(err) {
			return err
		}
		if err == nil {
			if record.Task.Status == tasks.StatusSucceeded {
				return nil
			}
			changed, err := tasksdata.FinishMetadata(ctx, tx, id, tasks.StatusFailed, 0)
			if err != nil {
				return err
			}
			if changed {
				slog.InfoContext(ctx, "Export task failed", "task_id", id, "reason", code)
			}
		}
		// An invalid snapshot has no allocated output object to retire.
		if location.Path == "" {
			return nil
		}
		return writer.EnqueueExportCleanup(ctx, id, location)
	}))
}

// exportSnapshot captures execution input in one statement's MVCC snapshot: the project, its
// chosen pages, each page's sources with their current texts, and the ready original. The
// rows stay flat and nullable, so an empty project or an empty page is preserved without
// another read; Go only groups the native columns into the frozen business value.
func (w *exportWriter) exportSnapshot(ctx context.Context, projectID int64, in delivery.ExportInput) (delivery.Snapshot, error) {
	// The aliases are fixed before any column reference is built; Ent assigns t1/t2 to a
	// joined table that has no alias of its own, which would invalidate earlier references.
	projectRow := entsql.Table(projectdetail.Table).As("p")
	projectRow.SetDialect(dialect.Postgres)
	pageRow := entsql.Table(page.Table).As("f")
	pageRow.SetDialect(dialect.Postgres)
	sourceRow := entsql.Table(sourcedetail.Table).As("src")
	sourceRow.SetDialect(dialect.Postgres)
	translationRow := entsql.Table(currenttranslation.Table).As("t")
	translationRow.SetDialect(dialect.Postgres)
	proofRow := entsql.Table(currentproof.Table).As("pr")
	proofRow.SetDialect(dialect.Postgres)
	assetRow := entsql.Table(asset.Table).As("a")
	assetRow.SetDialect(dialect.Postgres)

	query := entsql.Dialect(dialect.Postgres).Select()
	query.From(projectRow)
	query.AppendSelectAs(projectRow.C(projectdetail.FieldID), "project_id")
	query.AppendSelectAs(projectRow.C(projectdetail.FieldName), "project_name")
	query.AppendSelectAs(projectRow.C(projectdetail.FieldDescription), "project_description")
	query.AppendSelectAs(projectRow.C(projectdetail.FieldStatus), "project_status")
	query.AppendSelectAs(projectRow.C(projectdetail.FieldSourceLanguage), "source_language")
	query.AppendSelectAs(projectRow.C(projectdetail.FieldTargetLanguage), "target_language")
	query.AppendSelectAs(projectRow.C(projectdetail.FieldCollectionLabel), "collection_label")
	query.AppendSelectAs(pageRow.C(page.FieldID), "page_id")
	query.AppendSelectAs(pageRow.C(page.FieldDisplayName), "page_display_name")
	query.AppendSelectAs(pageRow.C(page.FieldName), "page_path")
	query.AppendSelectAs(pageRow.C(page.FieldKind), "page_kind")
	query.AppendSelectAs(pageRow.C(page.FieldAssetID), "page_asset_id")
	query.AppendSelectAs(sourceRow.C(sourcedetail.FieldID), "source_id")
	query.AppendSelectAs(sourceRow.C(sourcedetail.FieldRaw), "source_raw")
	query.AppendSelectAs(sourceRow.C(sourcedetail.FieldX), "source_x")
	query.AppendSelectAs(sourceRow.C(sourcedetail.FieldY), "source_y")
	query.AppendSelectAs(sourceRow.C(sourcedetail.FieldPositionType), "source_position_type")
	query.AppendSelectAs(sourceRow.C(sourcedetail.FieldRequirement), "source_requirement")
	query.AppendSelectAs(translationRow.C(currenttranslation.FieldContent), "translation_content")
	query.AppendSelectAs(proofRow.C(currentproof.FieldContent), "proof_content")
	query.AppendSelectAs(assetRow.C(asset.FieldStatus), "asset_status")
	query.AppendSelectAs(assetRow.C(asset.FieldAccessState), "asset_access_state")
	query.AppendSelectAs(assetRow.C(asset.FieldPath), "asset_path")

	// The chosen page keeps the caller's scope and the two translatable kinds in its join
	// condition, so pages outside the request never enter the row set.
	pageOn := []*entsql.Predicate{
		entsql.ColumnsEQ(pageRow.C(page.FieldProjectID), projectRow.C(projectdetail.FieldID)),
		entsql.In(pageRow.C(page.FieldKind), "image", "text"),
	}
	if in.ScopePageID != nil {
		pageOn = append(pageOn, entsql.EQ(pageRow.C(page.FieldID), *in.ScopePageID))
	}
	query.LeftJoin(pageRow).OnP(entsql.And(pageOn...))
	query.LeftJoin(sourceRow).On(sourceRow.C(sourcedetail.FieldPageID), pageRow.C(page.FieldID))
	query.LeftJoin(translationRow).On(translationRow.C(currenttranslation.FieldSourceID), sourceRow.C(sourcedetail.FieldID))
	query.LeftJoin(proofRow).On(proofRow.C(currentproof.FieldSourceID), sourceRow.C(sourcedetail.FieldID))
	query.LeftJoin(assetRow).OnP(entsql.And(
		entsql.ColumnsEQ(assetRow.C(asset.FieldID), pageRow.C(page.FieldAssetID)),
		entsql.ColumnsEQ(assetRow.C(asset.FieldProjectID), projectRow.C(projectdetail.FieldID)),
	))
	query.Where(entsql.EQ(projectRow.C(projectdetail.FieldID), projectID))
	query.OrderBy(pageRow.C(page.FieldOrderKey), pageRow.C(page.FieldID),
		sourceRow.C(sourcedetail.FieldOrder), sourceRow.C(sourcedetail.FieldID))

	rows, err := postgres.EntMany[struct {
		ProjectID          int64    `db:"project_id"`
		ProjectName        string   `db:"project_name"`
		ProjectDescription string   `db:"project_description"`
		ProjectStatus      string   `db:"project_status"`
		SourceLanguage     string   `db:"source_language"`
		TargetLanguage     string   `db:"target_language"`
		CollectionLabel    string   `db:"collection_label"`
		PageID             *int64   `db:"page_id"`
		PageDisplayName    *string  `db:"page_display_name"`
		PagePath           *string  `db:"page_path"`
		PageKind           *string  `db:"page_kind"`
		PageAssetID        *int64   `db:"page_asset_id"`
		SourceID           *int64   `db:"source_id"`
		SourceRaw          *string  `db:"source_raw"`
		SourceX            *float64 `db:"source_x"`
		SourceY            *float64 `db:"source_y"`
		SourcePositionType *string  `db:"source_position_type"`
		SourceRequirement  *string  `db:"source_requirement"`
		TranslationContent *string  `db:"translation_content"`
		ProofContent       *string  `db:"proof_content"`
		AssetStatus        *string  `db:"asset_status"`
		AssetAccessState   *string  `db:"asset_access_state"`
		AssetPath          *string  `db:"asset_path"`
	}](ctx, w.tx, query)
	if err != nil {
		return delivery.Snapshot{}, err
	}
	// The project row is left joined, so a missing project yields no row at all, while an
	// invalid page scope yields the project row with every page column absent.
	if len(rows) == 0 || (in.ScopePageID != nil && rows[0].PageID == nil) {
		return delivery.Snapshot{}, pgx.ErrNoRows
	}
	text := func(value *string) string {
		if value == nil {
			return ""
		}
		return *value
	}
	snapshot := delivery.Snapshot{
		Version: 2, Mode: in.Mode,
		Warnings: []delivery.Warning{}, Pages: []delivery.ExportPage{},
		Project: delivery.SnapshotProject{
			ID: rows[0].ProjectID, Name: rows[0].ProjectName, Description: rows[0].ProjectDescription,
			SourceLanguage: rows[0].SourceLanguage, CollectionLabel: rows[0].CollectionLabel,
			Status: rows[0].ProjectStatus, TargetLanguage: rows[0].TargetLanguage,
		},
	}
	pageIndex := -1
	for _, row := range rows {
		if row.PageID == nil {
			continue
		}
		if pageIndex < 0 || snapshot.Pages[pageIndex].PageID != *row.PageID {
			entry := delivery.ExportPage{
				PageID: *row.PageID, Path: text(row.PagePath), Kind: text(row.PageKind),
				AssetID: row.PageAssetID, Sources: []delivery.ExportSource{},
			}
			if row.PageDisplayName != nil {
				entry.DisplayName = *row.PageDisplayName
			}
			// Only an original that is ready, open and owned by this project is exportable.
			if row.AssetStatus != nil && *row.AssetStatus == "ready" &&
				row.AssetAccessState != nil && *row.AssetAccessState == "open" && row.AssetPath != nil {
				entry.ObjectRef = &delivery.ObjectRef{Path: *row.AssetPath}
			}
			snapshot.Pages = append(snapshot.Pages, entry)
			pageIndex = len(snapshot.Pages) - 1
		}
		if row.SourceID == nil {
			continue
		}
		// The rows arrive ordered per page, so the running position is the page's own order.
		value := delivery.ExportSource{
			SourceID: *row.SourceID, DisplayOrder: len(snapshot.Pages[pageIndex].Sources) + 1,
			X: row.SourceX, Y: row.SourceY, PositionType: row.SourcePositionType,
		}
		if row.SourceRequirement != nil {
			value.Requirement = *row.SourceRequirement
		}
		switch {
		case value.Requirement == "separator":
			value.Content = text(row.SourceRaw)
		case in.Mode == "proofread_only":
			value.Content = text(row.ProofContent)
		default:
			value.Content = text(row.TranslationContent)
		}
		snapshot.Pages[pageIndex].Sources = append(snapshot.Pages[pageIndex].Sources, value)
	}
	return snapshot, nil
}

// CreateExport writes one queued task; the shared row owns status and creation time.
func (w *exportWriter) CreateExport(ctx context.Context, projectID int64, actorID int64, in delivery.ExportInput, output delivery.ObjectRef) (delivery.ExportTask, error) {
	return w.createExport(ctx, projectID, actorID, in, output, 0)
}

// admitExport serializes one project's export admission and enforces its per-format active slot.
// The project row is locked first, so two concurrent requests for the same format cannot both see
// an empty slot; the task/detail rows themselves are then written by the caller in this transaction.
func (w *exportWriter) admitExport(ctx context.Context, projectID int64, format string) error {
	client := postgres.ORM(w.tx)
	if _, err := client.Project.Query().Where(project.IDEQ(projectID)).Select(project.FieldID).ForUpdate().Only(ctx); err != nil {
		return err
	}
	taskRow := postgres.Table(task.Table, "t")
	runRow := postgres.Table("work_run", "r")
	detailRow := postgres.Table("export_run", "e")
	slot := entsql.Dialect(dialect.Postgres).Select(taskRow.C(task.FieldID)).From(taskRow).
		Join(runRow).On(taskRow.C(task.FieldRunID), runRow.C("id")).
		Join(detailRow).On(detailRow.C("run_id"), runRow.C("id")).
		Where(entsql.And(entsql.EQ(runRow.C("project_id"), projectID),
			entsql.In(taskRow.C(task.FieldStatus), tasks.StatusQueued, tasks.StatusRunning),
			entsql.EQ(detailRow.C("format"), format)))
	occupied, err := postgres.Eval[bool](ctx, w.tx, entsql.Exists(slot))
	if err != nil {
		return err
	}
	if occupied {
		return &biz.Error{Code: biz.CodeConflict, Message: "当前项目已有相同格式的导出任务正在排队或执行，请等待任务完成或取消后再创建。"}
	}
	return nil
}

// createExport admits the work run, its export detail, the generic task and the
// frozen page item in the caller's transaction. Content is read only at execution.
func (w *exportWriter) createExport(ctx context.Context, projectID int64, actorID int64, in delivery.ExportInput, output delivery.ObjectRef, retryCount int) (delivery.ExportTask, error) {
	if err := w.admitExport(ctx, projectID, in.Format); err != nil {
		return delivery.ExportTask{}, err
	}
	if output.Path == "" {
		return delivery.ExportTask{}, postgres.ErrInvalid("Export output path required")
	}
	projectRow, err := postgres.ORM(w.tx).Project.Query().Where(project.IDEQ(projectID)).
		Select(project.FieldProjectSetID, project.FieldName).Only(ctx)
	if err != nil {
		return delivery.ExportTask{}, err
	}
	scope, pageID := "project", int64(0)
	name := projectRow.Name
	if in.ScopePageID != nil {
		pageRow, pageErr := postgres.ORM(w.tx).Page.Query().Where(page.IDEQ(*in.ScopePageID), page.ProjectIDEQ(projectID)).
			Select(page.FieldDisplayName, page.FieldName, page.FieldKind).Only(ctx)
		if pageErr != nil {
			return delivery.ExportTask{}, pageErr
		}
		if pageRow.Kind != "image" && pageRow.Kind != "text" {
			return delivery.ExportTask{}, postgres.ErrInvalid("Export requires an image or text page")
		}
		scope, pageID = "page", *in.ScopePageID
		name = pageRow.DisplayName
		if name == "" {
			name = pageRow.Name
		}
	}
	runStore := tasksdata.NewStore(w.tx)
	run, err := runStore.CreateRun(ctx, tasks.WorkRun{Kind: tasks.KindExport, Scope: scope,
		ProjectSetID: projectRow.ProjectSetID, ProjectID: projectID, PageID: pageID, InitiatedBy: actorID, RetryCount: retryCount})
	if err != nil {
		return delivery.ExportTask{}, err
	}
	if err = runStore.CreateExportDetail(ctx, run.ID, in.Mode, in.Format, output.Path, 0); err != nil {
		return delivery.ExportTask{}, err
	}
	id, err := postgres.NextID(ctx, w.tx)
	if err != nil {
		return delivery.ExportTask{}, err
	}
	metadata, err := tasksdata.CreateMetadata(ctx, w.tx, tasks.Metadata{ID: id, Kind: tasks.KindExport, ProjectID: projectID,
		InitiatedBy: actorID, RetryCount: retryCount})
	if err != nil {
		return delivery.ExportTask{}, err
	}
	if err = runStore.AttachTask(ctx, id, run.ID); err != nil {
		return delivery.ExportTask{}, err
	}
	if _, err = runStore.CreateItem(ctx, tasks.TaskItem{RunID: run.ID, TaskID: id, Ordinal: 0,
		ProjectID: projectID, PageID: pageID, DisplayName: name}); err != nil {
		return delivery.ExportTask{}, err
	}
	return delivery.ExportTask{Base: metadata, ScopePageID: in.ScopePageID, Mode: in.Mode, Format: in.Format}, nil
}

// RetryExport always creates a new task; the format slot remains a concurrency constraint.
func (w *exportWriter) RetryExport(ctx context.Context, original delivery.ExportRecord, actorID int64, output delivery.ObjectRef) (delivery.ExportTask, error) {
	in := delivery.ExportInput{ScopePageID: original.Task.ScopePageID, Mode: original.Task.Mode, Format: original.Task.Format}
	value, err := w.createExport(ctx, original.Task.ProjectID, actorID, in, output, original.Task.RetryCount+1)
	if err != nil {
		return delivery.ExportTask{}, err
	}
	if err = w.EnqueueExport(ctx, value.ID); err != nil {
		return delivery.ExportTask{}, err
	}
	return value, nil
}

// EnqueueExport inserts the worker job in the same transaction as the task row.
func (w *exportWriter) EnqueueExport(ctx context.Context, id int64) error {
	_, err := w.queue.InsertTx(ctx, w.tx, queuedata.TaskArgs{TaskID: id}, &river.InsertOpts{MaxAttempts: 3})
	return err
}

// LockExport reads task metadata and the output binding for update.
func (w *exportWriter) LockExport(ctx context.Context, id int64) (delivery.ExportRecord, error) {
	return readExportRecord(ctx, w.tx, id, true)
}

// LockProject serializes all artifact completion and retirement in the project.
func (w *exportWriter) LockProject(ctx context.Context, id int64) error {
	_, err := postgres.ORM(w.tx).Project.Query().Where(project.IDEQ(id)).ForUpdate().Only(ctx)
	return err
}

// CancelExport records one cancellation in the shared execution row.
func (w *exportWriter) CancelExport(ctx context.Context, value delivery.ExportTask) (delivery.ExportTask, error) {
	changed, err := tasksdata.FinishMetadata(ctx, w.tx, value.ID, tasks.StatusCancelled, 0)
	if err != nil {
		return delivery.ExportTask{}, err
	}
	if !changed {
		return delivery.ExportTask{}, postgres.ErrConflict("Export is already finished")
	}
	record, err := readExportRecord(ctx, w.tx, value.ID, false)
	if err != nil {
		return delivery.ExportTask{}, err
	}
	return record.Task, nil
}

// CompleteExport creates the ready artifact, fills the detail pointer, records the fixed storage
// size on the shared row and publishes the notification in one transaction.
func (w *exportWriter) CompleteExport(ctx context.Context, value delivery.ExportTask, artifact delivery.Artifact) (delivery.ExportTask, error) {
	client := postgres.ORM(w.tx)
	// The artifact row is created already ready, because the object exists by now.
	artifactRow, err := client.Asset.Create().
		SetProjectID(value.ProjectID).
		SetPurpose(tasks.KindExport).
		SetName(artifact.Name).
		SetPath(artifact.Location.Path).
		SetSizeBytes(artifact.Size).
		SetContentType(artifact.ContentType).
		SetChecksum(artifact.Checksum).
		SetStatus("ready").
		Save(ctx)
	if err != nil {
		return delivery.ExportTask{}, err
	}
	runID, err := client.Task.Query().Where(task.IDEQ(value.ID)).Select(task.FieldRunID).Only(ctx)
	if err != nil {
		return delivery.ExportTask{}, err
	}
	if runID.RunID == nil {
		return delivery.ExportTask{}, postgres.ErrInvalid("Export task has no work run")
	}
	if _, err = client.ExportRun.Update().Where(exportrun.IDEQ(*runID.RunID)).
		SetArtifactAssetID(artifactRow.ID).Save(ctx); err != nil {
		return delivery.ExportTask{}, err
	}
	changed, err := tasksdata.FinishMetadata(ctx, w.tx, value.ID, tasks.StatusSucceeded, artifact.Size)
	if err != nil {
		return delivery.ExportTask{}, err
	}
	if !changed {
		return delivery.ExportTask{}, postgres.ErrConflict("Export is already finished")
	}
	if err := postgres.Notify(ctx, w.tx, value.ProjectID, value.ID, tasks.KindExport); err != nil {
		return delivery.ExportTask{}, err
	}
	if err := w.pruneExportArtifacts(ctx, value.ProjectID); err != nil {
		return delivery.ExportTask{}, err
	}
	record, err := readExportRecord(ctx, w.tx, value.ID, false)
	if err != nil {
		return delivery.ExportTask{}, err
	}
	return record.Task, nil
}
