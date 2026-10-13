package data

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"poncis/backend/internal/biz/delivery"
	entmodel "poncis/backend/internal/data/ent"
	"poncis/backend/internal/data/ent/asset"
	"poncis/backend/internal/data/ent/exporttask"
	"poncis/backend/internal/data/ent/project"
	"poncis/backend/internal/data/postgres"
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
		ID:                row.ID,
		ProjectID:         row.ProjectID,
		TeamID:            row.TeamID,
		UserID:            row.UserID,
		Purpose:           row.Purpose,
		Name:              row.Name,
		DisplayName:       row.DisplayName,
		Location:          delivery.ObjectRef{Path: row.Path},
		SizeBytes:         row.SizeBytes,
		ContentType:       row.ContentType,
		Width:             row.Width,
		Height:            row.Height,
		Checksum:          row.Checksum,
		Status:            row.Status,
		AccessState:       row.AccessState,
		Retention:         row.Retention,
		UnavailableReason: row.UnavailableReason,
		CreatedAt:         row.CreatedAt,
		OperationKey:      row.OperationKey,
	}
}

// exportValue projects one task together with the snapshot it froze.
func exportValue(row *entmodel.ExportTask) (delivery.ExportRecord, error) {
	task := delivery.ExportTask{
		ID:              row.ID,
		ProjectID:       row.ProjectID,
		TargetID:        row.TargetID,
		ScopeFileID:     row.ScopeFileID,
		Mode:            row.Mode,
		Format:          row.Format,
		Status:          row.Status,
		ArtifactAssetID: row.ArtifactAssetID,
		CreatedBy:       row.CreatedBy,
		Error:           row.Error,
		RequestKey:      row.RequestKey,
		CreatedAt:       row.CreatedAt,
	}
	snapshot := delivery.Snapshot{}
	if len(row.InputSnapshotJSON) > 0 {
		if err := json.Unmarshal(row.InputSnapshotJSON, &snapshot); err != nil {
			return delivery.ExportRecord{}, err
		}
	}
	return delivery.ExportRecord{Task: task, Snapshot: snapshot}, nil
}

// Asset reads one asset without locking it.
func (r *DeliveryRepository) Asset(ctx context.Context, id int64) (delivery.Asset, error) {
	value, err := readAsset(ctx, r.db, id)
	return value, storageError(err)
}

// WithinAssets owns one asset transaction with the shared helpers: attribution binding, one commit,
// and a rollback with timeout on error or panic.
func (r *DeliveryRepository) WithinAssets(ctx context.Context, actorID int64, run func(delivery.AssetWriter) error) error {
	return storageError(postgres.InTx(ctx, r.db, func(tx pgx.Tx) error {
		if err := postgres.BindEditActor(ctx, tx, actorID); err != nil {
			return err
		}
		return run(&assetWriter{tx: tx})
	}))
}

// MarkUploadFailed downgrades a pending upload; an object that is already ready is never touched.
func (r *DeliveryRepository) MarkUploadFailed(ctx context.Context, id int64) error {
	err := postgres.ORM(r.db).Asset.Update().
		Where(asset.IDEQ(id), asset.StatusEQ("pending")).
		SetStatus("unavailable").
		SetUnavailableReason("upload_failed").
		Exec(ctx)
	return storageError(err)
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

func readAsset(ctx context.Context, db postgres.DBTX, id int64) (delivery.Asset, error) {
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
	var status string
	if err := w.tx.QueryRow(ctx, `SELECT status FROM projects WHERE id=$1 FOR NO KEY UPDATE`, in.ProjectID).Scan(&status); err != nil {
		return state, err
	}
	state.ProjectArchived = status == "archived"
	if in.ExcludeFileID != nil {
		if err := w.tx.QueryRow(ctx, `WITH RECURSIVE ancestors AS (
 SELECT id,parent_id,kind,archived FROM files WHERE id=$1 AND project_id=$2
 UNION ALL SELECT f.id,f.parent_id,f.kind,f.archived FROM files f JOIN ancestors a ON f.id=a.parent_id
) SELECT (SELECT kind FROM ancestors WHERE id=$1),bool_or(archived) FROM ancestors HAVING count(*)>0`, *in.ExcludeFileID, in.ProjectID).Scan(&state.FileKind, &state.FileArchived); err != nil {
			return state, err
		}
	}
	if err := w.tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM files WHERE project_id=$1 AND NOT archived AND kind<>'folder' AND name=$2 AND ($3::bigint IS NULL OR id<>$3))`, in.ProjectID, in.Name, in.ExcludeFileID).Scan(&state.NameTaken); err != nil {
		return state, err
	}
	if in.ExcludeFileID == nil && (in.Kind == "image" || in.Kind == "text") {
		if err := w.tx.QueryRow(ctx, `SELECT count(*) FROM files WHERE project_id=$1 AND NOT archived AND kind IN ('image','text')`, in.ProjectID).Scan(&state.PageCount); err != nil {
			return state, err
		}
	}
	return state, nil
}

// CreateUpload writes one pending asset. The unique relative path and short extension
// belong here; access state, retention and creation time are database defaults.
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
	// The database owns access_state, retention and created_at; absent coordinates stay NULL.
	row, err := client.Asset.Create().
		SetID(id).
		SetProjectID(in.ProjectID).
		SetPurpose(purpose).
		SetName(in.Name).
		SetDisplayName(in.DisplayName).
		SetPath(location.Path).
		SetSizeBytes(in.Size).
		SetContentType(in.ContentType).
		SetNillableWidth(in.Width).
		SetNillableHeight(in.Height).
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

// StoreAsset writes only the mutable storage facts of an asset: status, access, reason, size,
// content type and checksum. Owner, name, path and purpose are never touched here, and
// a nil storage pointer skips its column while a nil reason clears it.
func (w *assetWriter) StoreAsset(ctx context.Context, value delivery.Asset) (delivery.Asset, error) {
	client := postgres.ORM(w.tx)
	update := client.Asset.UpdateOneID(value.ID).
		SetStatus(value.Status).
		SetAccessState(value.AccessState)
	if value.UnavailableReason != nil {
		update = update.SetUnavailableReason(*value.UnavailableReason)
	} else {
		update = update.ClearUnavailableReason()
	}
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

// Export reads one task and its frozen snapshot.
func (r *DeliveryRepository) Export(ctx context.Context, id int64) (delivery.ExportRecord, error) {
	row, err := postgres.ORM(r.db).ExportTask.Query().Where(exporttask.IDEQ(id)).Only(ctx)
	if err != nil {
		return delivery.ExportRecord{}, storageError(err)
	}
	record, err := exportValue(row)
	if err != nil {
		return delivery.ExportRecord{}, storageError(err)
	}
	return record, nil
}

// WithinExport owns one export transaction, including the queue the task is enqueued on.
func (r *DeliveryRepository) WithinExport(ctx context.Context, actorID int64, run func(delivery.ExportWriter) error) error {
	return storageError(postgres.InTx(ctx, r.db, func(tx pgx.Tx) error {
		if err := postgres.BindEditActor(ctx, tx, actorID); err != nil {
			return err
		}
		return run(&exportWriter{assetWriter: &assetWriter{tx: tx}, queue: r.queue})
	}))
}

// ClaimExport moves one task to running, but never re-runs a terminal task.
func (r *DeliveryRepository) ClaimExport(ctx context.Context, id int64) (delivery.ExportRecord, bool, error) {
	claimed, err := postgres.ORM(r.db).ExportTask.UpdateOneID(id).
		Where(exporttask.StatusIn("queued", "running")).
		SetStatus("running").
		ClearError().
		Save(ctx)
	if entmodel.IsNotFound(err) {
		return delivery.ExportRecord{}, false, nil
	}
	if err != nil {
		return delivery.ExportRecord{}, false, storageError(err)
	}
	record, err := exportValue(claimed)
	if err != nil {
		return delivery.ExportRecord{}, false, storageError(err)
	}
	return record, true, nil
}

// FailExport records one failure without ever overwriting a terminal task.
func (r *DeliveryRepository) FailExport(ctx context.Context, id int64, code string, location delivery.ObjectRef) error {
	return storageError(postgres.InTx(ctx, r.db, func(tx pgx.Tx) error {
		writer := &exportWriter{assetWriter: &assetWriter{tx: tx}, queue: r.queue}
		record, err := writer.LockExport(ctx, id)
		if err != nil && !entmodel.IsNotFound(err) {
			return err
		}
		if err == nil {
			if record.Task.Status == "succeeded" {
				return nil
			}
			if record.Task.Status != "cancelled" {
				if err := postgres.ORM(tx).ExportTask.UpdateOneID(id).SetStatus("failed").SetError(code).Exec(ctx); err != nil {
					return err
				}
			}
		}
		// An invalid snapshot has no allocated output object to retire.
		if location.Path == "" {
			return nil
		}
		return writer.EnqueueExportCleanup(ctx, id, location)
	}))
}

// Operation runs one idempotent export request inside this transaction. The callback answers with the
// bare task identifier, which is serialized here so nothing above the data layer sees the operation
// record; a replayed key answers from that stored result.
func (w *exportWriter) Operation(ctx context.Context, projectID int64, actorID int64, key string, in delivery.ExportInput, run func() (int64, error)) (int64, error) {
	result, err := postgres.Operation(ctx, w.tx, projectID, actorID, "export", key, in, func() (json.RawMessage, error) {
		value, err := run()
		if err != nil {
			return nil, err
		}
		return json.Marshal(struct {
			TaskID int64 `json:"task_id,string"`
		}{TaskID: value})
	})
	if err != nil {
		return 0, err
	}
	var answer struct {
		TaskID int64 `json:"task_id,string"`
	}
	if err := json.Unmarshal(result, &answer); err != nil {
		return 0, err
	}
	return answer.TaskID, nil
}

// Freeze captures every exported fact at one statement's MVCC snapshot. The surrounding
// transaction stays READ COMMITTED so a receipt committed while waiting on its key can replay.
func (w *exportWriter) Freeze(ctx context.Context, projectID int64, in delivery.ExportInput) (delivery.Snapshot, error) {
	var raw json.RawMessage
	err := w.tx.QueryRow(ctx, `
WITH RECURSIVE tree AS (
 SELECT f.*,f.name AS path,ARRAY[f.order_key] AS order_path,ARRAY[f.id] AS id_path
 FROM files f WHERE f.project_id=$1 AND f.parent_id IS NULL AND NOT f.archived
 UNION ALL
 SELECT f.*,t.path||'/'||f.name,t.order_path||f.order_key,t.id_path||f.id
 FROM files f JOIN tree t ON f.parent_id=t.id WHERE NOT f.archived
), scope AS (
 SELECT id FROM tree WHERE id=$2::bigint
 UNION ALL
 SELECT f.id FROM tree f JOIN scope p ON f.parent_id=p.id
), chosen AS (
 SELECT f.*,v.asset_id FROM tree f JOIN file_versions v ON v.id=f.active_version_id
 WHERE f.kind IN('image','text','attachment') AND ($2::bigint IS NULL OR f.id IN(SELECT id FROM scope))
)
SELECT jsonb_build_object(
 'version',2,'mode',$3::text,'warnings','[]'::jsonb,
 'project',jsonb_build_object(
  'id',p.id::text,'target_id',target.id::text,'name',p.name,'description',p.description,
  'source_language',p.source_language,'source_title',COALESCE(p.source_title,''),
  'target_title',COALESCE(p.target_title,''),'collection_label',p.collection_label,
  'tags',p.tags,'status',p.status,'target_language',target.language_code,'target_description',target.description
 ),
 'files',(
  SELECT COALESCE(jsonb_agg(jsonb_build_object(
   'file_id',f.id::text,'display_name',f.display_name,'path',f.path,'kind',f.kind,'asset_id',f.asset_id::text,
   'object_ref',CASE WHEN a.status='ready' AND a.access_state='open' THEN jsonb_build_object(
    'path',a.path
   ) ELSE NULL END,
   'sources',(
    SELECT COALESCE(jsonb_agg(jsonb_build_object(
     'source_id',src.id::text,
     'display_order',src.display_order,
     'content',CASE WHEN src.requirement='separator' THEN src.content ELSE COALESCE(t.content,'') END,
     'requirement',src.requirement,'x',src.x,'y',src.y,
     'position_type',src.position_type
    ) ORDER BY src.order_key,src.id),'[]'::jsonb)
    FROM (
     SELECT s.*,row_number() OVER(ORDER BY s.order_key,s.id) AS display_order
     FROM sources s WHERE s.file_version_id=f.active_version_id AND NOT s.archived
    ) src
    LEFT JOIN translations t ON t.source_id=src.id AND t.target_id=target.id AND t.content<>''
     AND ($3='draft' OR (t.selected AND t.source_text_version=src.text_version))
    WHERE src.requirement<>'ignored'
   )
  ) ORDER BY f.order_path,f.id_path),'[]'::jsonb)
  FROM chosen f LEFT JOIN assets a ON a.id=f.asset_id AND a.project_id=$1
 )
)
FROM project_details p JOIN target_details target ON target.project_id=p.id
WHERE p.id=$1 AND ($2::bigint IS NULL OR EXISTS(SELECT 1 FROM tree WHERE id=$2))`,
		projectID, in.ScopeFileID, in.Mode).Scan(&raw)
	if err != nil {
		return delivery.Snapshot{}, err
	}
	var snapshot delivery.Snapshot
	if err = json.Unmarshal(raw, &snapshot); err != nil {
		return delivery.Snapshot{}, err
	}
	return snapshot, nil
}

// CreateExport writes one queued task; the database owns status, error, artifact and creation time.
func (w *exportWriter) CreateExport(ctx context.Context, projectID int64, actorID int64, key string, in delivery.ExportInput, snapshot delivery.Snapshot) (delivery.ExportTask, error) {
	client := postgres.ORM(w.tx)
	id, err := postgres.NextID(ctx, w.tx)
	if err != nil {
		return delivery.ExportTask{}, err
	}
	snapshot.ID = id
	encoded, err := json.Marshal(snapshot)
	if err != nil {
		return delivery.ExportTask{}, err
	}
	row, err := client.ExportTask.Create().
		SetID(id).
		SetProjectID(projectID).
		SetTargetID(snapshot.Project.TargetID).
		SetNillableScopeFileID(in.ScopeFileID).
		SetMode(in.Mode).
		SetFormat(in.Format).
		SetInputSnapshotJSON(encoded).
		SetCreatedBy(actorID).
		SetRequestKey(key).
		Save(ctx)
	if err != nil {
		return delivery.ExportTask{}, err
	}
	row, err = client.ExportTask.Query().Where(exporttask.IDEQ(row.ID)).Only(ctx)
	if err != nil {
		return delivery.ExportTask{}, err
	}
	record, err := exportValue(row)
	if err != nil {
		return delivery.ExportTask{}, err
	}
	return record.Task, nil
}

// EnqueueExport inserts the worker job in the same transaction as the task row.
func (w *exportWriter) EnqueueExport(ctx context.Context, id int64) error {
	_, err := w.queue.InsertTx(ctx, w.tx, ExportArgs{TaskID: id}, &river.InsertOpts{MaxAttempts: 3})
	return err
}

// LockExport reads one task for update together with its snapshot.
func (w *exportWriter) LockExport(ctx context.Context, id int64) (delivery.ExportRecord, error) {
	row, err := postgres.ORM(w.tx).ExportTask.Query().Where(exporttask.IDEQ(id)).ForUpdate().Only(ctx)
	if err != nil {
		return delivery.ExportRecord{}, err
	}
	return exportValue(row)
}

// LockProject serializes all artifact completion and retirement in the project.
func (w *exportWriter) LockProject(ctx context.Context, id int64) error {
	_, err := postgres.ORM(w.tx).Project.Query().Where(project.IDEQ(id)).ForUpdate().Only(ctx)
	return err
}

// CancelExport records one cancellation.
func (w *exportWriter) CancelExport(ctx context.Context, value delivery.ExportTask) (delivery.ExportTask, error) {
	client := postgres.ORM(w.tx)
	row, err := client.ExportTask.UpdateOneID(value.ID).SetStatus("cancelled").Save(ctx)
	if err != nil {
		return delivery.ExportTask{}, err
	}
	record, err := exportValue(row)
	if err != nil {
		return delivery.ExportTask{}, err
	}
	return record.Task, nil
}

// CompleteExport creates the ready artifact, marks the task succeeded and publishes the notification
// in one transaction.
func (w *exportWriter) CompleteExport(ctx context.Context, value delivery.ExportTask, artifact delivery.Artifact) (delivery.ExportTask, error) {
	client := postgres.ORM(w.tx)
	// The artifact row is created already ready, because the object exists by now.
	artifactRow, err := client.Asset.Create().
		SetProjectID(value.ProjectID).
		SetPurpose("export").
		SetName(artifact.Name).
		SetDisplayName(artifact.DisplayName).
		SetPath(artifact.Location.Path).
		SetSizeBytes(artifact.Size).
		SetContentType(artifact.ContentType).
		SetChecksum(artifact.Checksum).
		SetStatus("ready").
		Save(ctx)
	if err != nil {
		return delivery.ExportTask{}, err
	}
	row, err := client.ExportTask.UpdateOneID(value.ID).
		SetStatus("succeeded").
		SetArtifactAssetID(artifactRow.ID).
		ClearError().
		Save(ctx)
	if err != nil {
		return delivery.ExportTask{}, err
	}
	if err := postgres.Notify(ctx, w.tx, value.ProjectID, value.ID, "export"); err != nil {
		return delivery.ExportTask{}, err
	}
	if err := w.pruneExportArtifacts(ctx, value.ProjectID); err != nil {
		return delivery.ExportTask{}, err
	}
	record, err := exportValue(row)
	if err != nil {
		return delivery.ExportTask{}, err
	}
	return record.Task, nil
}
