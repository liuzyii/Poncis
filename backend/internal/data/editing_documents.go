package data

import (
	"context"

	entsql "entgo.io/ent/dialect/sql"
	"github.com/jackc/pgx/v5"

	"poncis/backend/internal/biz/editing"
	entmodel "poncis/backend/internal/data/ent"
	"poncis/backend/internal/data/ent/asset"
	"poncis/backend/internal/data/ent/comment"
	"poncis/backend/internal/data/ent/file"
	"poncis/backend/internal/data/ent/fileversion"
	entproject "poncis/backend/internal/data/ent/project"
	"poncis/backend/internal/data/ent/source"
	"poncis/backend/internal/data/postgres"
)

type documentWriter struct{ *editingWriter }

var _ editing.DocumentRepository = (*EditingRepository)(nil)
var _ editing.DocumentWriter = (*documentWriter)(nil)

// fileValue projects the business fields of one node; optional columns keep their absence.
func fileValue(row *entmodel.File) editing.File {
	return editing.File{
		ID:              row.ID,
		ProjectID:       row.ProjectID,
		Name:            row.Name,
		DisplayName:     row.DisplayName,
		Kind:            row.Kind,
		ParentID:        row.ParentID,
		ActiveVersionID: row.ActiveVersionID,
		OrderKey:        row.OrderKey,
		Version:         row.Version,
		Archived:        row.Archived,
	}
}

// versionValue preserves nullable timestamps and links.
func versionValue(row *entmodel.FileVersion) editing.FileVersion {
	value := editing.FileVersion{
		ID:                row.ID,
		FileID:            row.FileID,
		ProjectID:         row.ProjectID,
		VersionNo:         row.VersionNo,
		PreviousVersionID: row.PreviousVersionID,
		AssetID:           row.AssetID,
		SourceSetVersion:  row.SourceSetVersion,
		NoText:            row.NoText,
	}
	value.CreatedAt = row.CreatedAt
	return value
}

// ActivateVersion switches the original filename with the page, preserving the user's display name.
func (w *documentWriter) ActivateVersion(ctx context.Context, value editing.File, versionID int64) (editing.File, error) {
	client := postgres.ORM(w.tx)
	version, err := client.FileVersion.Query().Where(fileversion.IDEQ(versionID)).
		Select(fileversion.FieldAssetID).Only(ctx)
	if err != nil {
		return editing.File{}, err
	}
	update := client.File.UpdateOneID(value.ID).
		SetActiveVersionID(versionID).
		AddVersion(1)
	if version.AssetID != nil {
		original, err := client.Asset.Query().Where(asset.IDEQ(*version.AssetID)).Select(asset.FieldName).Only(ctx)
		if err != nil {
			return editing.File{}, err
		}
		update.SetName(original.Name)
	}
	row, err := update.Save(ctx)
	if err != nil {
		return editing.File{}, err
	}
	return fileValue(row), nil
}

// commentValue projects one note; the author and the optional target keep their absence.
func commentValue(row *entmodel.Comment) editing.Comment {
	return editing.Comment{
		ID:        row.ID,
		SourceID:  row.SourceID,
		ProjectID: row.ProjectID,
		Content:   row.Content,
		TargetID:  row.TargetID,
		UserID:    row.UserID,
		CreatedAt: row.CreatedAt,
		UpdatedAt: row.UpdatedAt,
		Version:   row.Version,
	}
}

// WithinDocument owns one document transaction with the shared helpers: attribution binding (which
// validates the actor id), one commit, and a rollback with timeout on error or panic. Storage and
// business failures are classified here, once, at the outer boundary.
func (r *EditingRepository) WithinDocument(ctx context.Context, actorID int64, command func(editing.DocumentWriter) error) error {
	return storageError(postgres.InTx(ctx, r.db, func(tx pgx.Tx) error {
		writer, err := newEditingWriter(ctx, tx, actorID)
		if err != nil {
			return err
		}
		return command(&documentWriter{writer})
	}))
}

// Files lists a chapter's nodes: roots first, then the recorded order inside each folder.
func (r *EditingRepository) Files(ctx context.Context, projectID int64) ([]editing.File, error) {
	rows, err := postgres.ORM(r.db).File.Query().
		Where(file.ProjectIDEQ(projectID)).
		Order(file.ByParentID(entsql.OrderNullsFirst()), file.ByOrderKey(), file.ByID()).
		All(ctx)
	if err != nil {
		return nil, storageError(err)
	}
	values := make([]editing.File, 0, len(rows))
	for _, row := range rows {
		values = append(values, fileValue(row))
	}
	return values, nil
}

// File reads one node.
func (r *EditingRepository) File(ctx context.Context, id int64) (editing.File, error) {
	row, err := postgres.ORM(r.db).File.Query().Where(file.IDEQ(id)).Only(ctx)
	if err != nil {
		return editing.File{}, storageError(err)
	}
	return fileValue(row), nil
}

// Versions lists a file's pages, newest number first.
func (r *EditingRepository) Versions(ctx context.Context, fileID int64) ([]editing.FileVersion, error) {
	rows, err := postgres.ORM(r.db).FileVersion.Query().
		Where(fileversion.FileIDEQ(fileID)).
		Order(fileversion.ByVersionNo(entsql.OrderDesc())).
		All(ctx)
	if err != nil {
		return nil, storageError(err)
	}
	values := make([]editing.FileVersion, 0, len(rows))
	for _, row := range rows {
		values = append(values, versionValue(row))
	}
	return values, nil
}

// FileVersion reads one page.
func (r *EditingRepository) FileVersion(ctx context.Context, id int64) (editing.FileVersion, error) {
	row, err := postgres.ORM(r.db).FileVersion.Query().Where(fileversion.IDEQ(id)).Only(ctx)
	if err != nil {
		return editing.FileVersion{}, storageError(err)
	}
	return versionValue(row), nil
}

// VersionSources lists one page's lines in reading order; a working view hides archived ones.
func (r *EditingRepository) VersionSources(ctx context.Context, versionID int64, includeArchived bool) ([]editing.Source, error) {
	values, err := readVersionSources(ctx, r.db, versionID, includeArchived)
	return values, storageError(err)
}

func readVersionSources(ctx context.Context, db postgres.DBTX, versionID int64, includeArchived bool) ([]editing.Source, error) {
	query := postgres.ORM(db).Source.Query().
		Where(source.FileVersionIDEQ(versionID)).
		Order(source.ByOrderKey(), source.ByID())
	if !includeArchived {
		query = query.Where(source.ArchivedEQ(false))
	}
	rows, err := query.All(ctx)
	if err != nil {
		return nil, err
	}
	values := make([]editing.Source, 0, len(rows))
	for _, row := range rows {
		values = append(values, sourceValue(row))
	}
	return values, nil
}

// Comments lists one line's notes in creation order.
func (r *EditingRepository) Comments(ctx context.Context, sourceID int64) ([]editing.Comment, error) {
	rows, err := postgres.ORM(r.db).Comment.Query().
		Where(comment.SourceIDEQ(sourceID)).
		Order(comment.ByCreatedAt(), comment.ByID()).
		All(ctx)
	if err != nil {
		return nil, storageError(err)
	}
	values := make([]editing.Comment, 0, len(rows))
	for _, row := range rows {
		values = append(values, commentValue(row))
	}
	return values, nil
}

// Comment reads one note.
func (r *EditingRepository) Comment(ctx context.Context, id int64) (editing.Comment, error) {
	row, err := postgres.ORM(r.db).Comment.Query().Where(comment.IDEQ(id)).Only(ctx)
	if err != nil {
		return editing.Comment{}, storageError(err)
	}
	return commentValue(row), nil
}

// Progress counts the chapter's required lines for one target, optionally scoped to one file. The
// archived-subtree exclusion and the current-page join are the reviewed storage-side statement.
func (r *EditingRepository) Progress(ctx context.Context, in editing.ProgressQuery) (editing.Progress, error) {
	row, err := postgres.One[struct {
		editing.Progress
		PendingVersionIDs []int64
	}](ctx, r.db, `WITH RECURSIVE tree AS (
		SELECT id,parent_id FROM files WHERE project_id=$1 AND parent_id IS NULL AND NOT archived
		UNION ALL SELECT f.id,f.parent_id FROM files f JOIN tree p ON f.parent_id=p.id WHERE NOT f.archived
	), scope AS (
		SELECT id FROM tree WHERE id=$3::bigint
		UNION ALL SELECT f.id FROM tree f JOIN scope p ON f.parent_id=p.id
	)
	SELECT count(*)::int AS required_count,
		count(*) FILTER(WHERE EXISTS(SELECT 1 FROM translations t WHERE t.source_id=s.id AND t.target_id=$2 AND t.content<>''))::int AS translated_count,
		count(*) FILTER(WHERE EXISTS(SELECT 1 FROM translations t WHERE t.source_id=s.id AND t.target_id=$2 AND t.selected AND t.source_text_version=s.text_version))::int AS selected_count,
		COALESCE((SELECT array_agg(v.id) FROM files image JOIN file_versions v ON v.id=image.active_version_id
			WHERE image.kind='image' AND v.asset_id IS NOT NULL AND NOT v.no_text
			AND image.id IN(SELECT id FROM tree) AND ($3::bigint IS NULL OR image.id IN(SELECT id FROM scope))
			AND NOT EXISTS(SELECT 1 FROM sources live WHERE live.file_version_id=v.id AND NOT live.archived)), '{}')::bigint[] AS pending_version_ids
	FROM sources s JOIN files f ON f.active_version_id=s.file_version_id
	WHERE s.project_id=$1 AND NOT s.archived AND NOT f.archived AND s.requirement='required'
	AND f.id IN(SELECT id FROM tree) AND ($3::bigint IS NULL OR f.id IN(SELECT id FROM scope))`, in.ProjectID, in.TargetID, in.FileID)
	if err != nil {
		return editing.Progress{}, storageError(err)
	}
	value := row.Progress
	if len(row.PendingVersionIDs) == 0 {
		return value, nil
	}
	rows, err := postgres.ORM(r.db).FileVersion.Query().Where(fileversion.IDIn(row.PendingVersionIDs...)).
		Select(fileversion.FieldID, fileversion.FieldSourceSetVersion).All(ctx)
	if err != nil {
		return editing.Progress{}, storageError(err)
	}
	versions := make([]editing.FileVersion, len(rows))
	for i, version := range rows {
		versions[i] = editing.FileVersion{ID: version.ID, SourceSetVersion: version.SourceSetVersion}
	}
	empty, err := emptyDiscoveryVersions(ctx, r.db, versions)
	if err != nil {
		return editing.Progress{}, storageError(err)
	}
	value.PendingRecognitionCount = len(versions) - len(empty)
	return value, nil
}

// LockChapter serializes structural document changes before file locks and returns whether
// the project is archived. Deletion may explicitly clean up an otherwise read-only project.
func (w *documentWriter) LockChapter(ctx context.Context, projectID int64) (bool, error) {
	row, err := postgres.ORM(w.tx).Project.Query().Where(entproject.IDEQ(projectID)).
		ForUpdate(entsql.WithLockClause("FOR NO KEY UPDATE")).Only(ctx)
	if err != nil {
		return false, err
	}
	w.rememberProject(projectID, row.Status == "archived")
	return row.Status == "archived", nil
}

// Asset reads one asset of the same chapter.
func (w *documentWriter) Asset(ctx context.Context, projectID int64, assetID int64) (editing.AssetReference, error) {
	row, err := postgres.ORM(w.tx).Asset.Query().
		Where(asset.IDEQ(assetID), asset.ProjectIDEQ(projectID)).
		ForShare().
		Only(ctx)
	if err != nil {
		return editing.AssetReference{}, err
	}
	reference := editing.AssetReference{
		ID:          row.ID,
		Name:        row.Name,
		Status:      row.Status,
		AccessState: row.AccessState,
		Purpose:     row.Purpose,
	}
	if row.ProjectID != nil {
		reference.ProjectID = *row.ProjectID
	}
	return reference, nil
}

// HasVersion reports whether a page belongs to one file.
func (w *documentWriter) HasVersion(ctx context.Context, fileID int64, versionID int64) (bool, error) {
	return postgres.ORM(w.tx).FileVersion.Query().
		Where(fileversion.IDEQ(versionID), fileversion.FileIDEQ(fileID)).
		Exist(ctx)
}

// HasRequired reports whether a page still holds a live required line.
func (w *documentWriter) HasRequired(ctx context.Context, versionID int64) (bool, error) {
	return postgres.ORM(w.tx).Source.Query().
		Where(source.FileVersionIDEQ(versionID), source.ArchivedEQ(false), source.RequirementEQ("required")).
		Exist(ctx)
}

// PageCount observes capacity while the caller holds the project's structural lock.
func (w *documentWriter) PageCount(ctx context.Context, projectID int64) (int, error) {
	var count int
	err := w.tx.QueryRow(ctx, `SELECT count(*) FROM files WHERE project_id=$1 AND NOT archived AND kind IN ('image','text')`, projectID).Scan(&count)
	return count, err
}

// CreateFile writes one node; the database owns archived and version.
func (w *documentWriter) CreateFile(ctx context.Context, draft editing.FileDraft) (editing.File, error) {
	client := postgres.ORM(w.tx)
	row, err := client.File.Create().
		SetProjectID(draft.ProjectID).
		SetName(draft.Name).
		SetDisplayName(draft.DisplayName).
		SetKind(draft.Kind).
		SetOrderKey(draft.OrderKey).
		Save(ctx)
	if err != nil {
		return editing.File{}, err
	}
	row, err = client.File.Query().Where(file.IDEQ(row.ID)).Only(ctx)
	if err != nil {
		return editing.File{}, err
	}
	return fileValue(row), nil
}

// StoreFile writes the editable title and order, preserving the original filename and page.
func (w *documentWriter) StoreFile(ctx context.Context, value editing.File) (editing.File, error) {
	client := postgres.ORM(w.tx)
	update := client.File.UpdateOneID(value.ID).
		SetDisplayName(value.DisplayName).
		SetOrderKey(value.OrderKey).
		AddVersion(1)
	row, err := update.Save(ctx)
	if err != nil {
		return editing.File{}, err
	}
	return fileValue(row), nil
}

// CreateVersion appends the next numbered page of a file and makes it the active one. No line is
// copied from the previous page.
func (w *documentWriter) CreateVersion(ctx context.Context, file editing.File, assetID *int64) (editing.FileVersion, error) {
	client := postgres.ORM(w.tx)
	next := 1
	latest, err := client.FileVersion.Query().
		Where(fileversion.FileIDEQ(file.ID)).
		Order(fileversion.ByVersionNo(entsql.OrderDesc())).
		First(ctx)
	if err != nil && !entmodel.IsNotFound(err) {
		return editing.FileVersion{}, err
	}
	if err == nil {
		next = latest.VersionNo + 1
	}
	row, err := client.FileVersion.Create().
		SetFileID(file.ID).
		SetProjectID(file.ProjectID).
		SetVersionNo(next).
		SetNillablePreviousVersionID(file.ActiveVersionID).
		SetNillableAssetID(assetID).
		Save(ctx)
	if err != nil {
		return editing.FileVersion{}, err
	}
	row, err = client.FileVersion.Query().Where(fileversion.IDEQ(row.ID)).Only(ctx)
	if err != nil {
		return editing.FileVersion{}, err
	}
	update := client.File.UpdateOneID(file.ID).SetActiveVersionID(row.ID).AddVersion(1)
	if assetID != nil {
		original, err := client.Asset.Query().Where(asset.IDEQ(*assetID)).Select(asset.FieldName).Only(ctx)
		if err != nil {
			return editing.FileVersion{}, err
		}
		update.SetName(original.Name)
	}
	if err := update.Exec(ctx); err != nil {
		return editing.FileVersion{}, err
	}
	return versionValue(row), nil
}

// ReplacePageImage changes only the locked current page's image. Its lines and all dependent
// records retain their identities; the source-set revision invalidates captured automation inputs.
func (w *documentWriter) ReplacePageImage(ctx context.Context, page editing.PageState, original editing.AssetReference) (editing.FileVersion, error) {
	client := postgres.ORM(w.tx)
	row, err := client.FileVersion.UpdateOneID(page.Version.ID).
		SetAssetID(original.ID).
		AddSourceSetVersion(1).
		Save(ctx)
	if err != nil {
		return editing.FileVersion{}, err
	}
	if err := client.File.UpdateOneID(page.File.ID).
		SetName(original.Name).
		AddVersion(1).
		Exec(ctx); err != nil {
		return editing.FileVersion{}, err
	}
	return versionValue(row), nil
}

// PageSources returns and locks the complete live set after its owning page has been locked.
func (w *documentWriter) PageSources(ctx context.Context, versionID int64) ([]editing.Source, error) {
	rows, err := postgres.ORM(w.tx).Source.Query().
		Where(source.FileVersionIDEQ(versionID), source.ArchivedEQ(false)).
		Order(source.ByOrderKey(), source.ByID()).
		ForUpdate().All(ctx)
	if err != nil {
		return nil, err
	}
	values := make([]editing.Source, 0, len(rows))
	for _, row := range rows {
		values = append(values, sourceValue(row))
	}
	return values, nil
}

// BumpSourceSetVersion also marks an already empty page as changed by an explicit clear.
func (w *documentWriter) BumpSourceSetVersion(ctx context.Context, version editing.FileVersion) (editing.FileVersion, error) {
	row, err := postgres.ORM(w.tx).FileVersion.UpdateOneID(version.ID).
		AddSourceSetVersion(1).Save(ctx)
	if err != nil {
		return editing.FileVersion{}, err
	}
	return versionValue(row), nil
}

// StoreNoText writes the page flag and advances the page's source-set version.
func (w *documentWriter) StoreNoText(ctx context.Context, version editing.FileVersion, noText bool) (editing.FileVersion, error) {
	client := postgres.ORM(w.tx)
	row, err := client.FileVersion.UpdateOneID(version.ID).
		SetNoText(noText).
		AddSourceSetVersion(1).
		Save(ctx)
	if err != nil {
		return editing.FileVersion{}, err
	}
	return versionValue(row), nil
}

// CreateSource inserts one line at its logical position on a locked page. The new row, shifted
// lines, page's structural version, no-text flag and history all belong to this transaction.
func (w *documentWriter) CreateSource(ctx context.Context, page editing.PageState, value editing.Source) (editing.Source, error) {
	client := postgres.ORM(w.tx)
	position, err := w.compactSources(ctx, page.Version.ID, 0, &value.OrderKey)
	if err != nil {
		return editing.Source{}, err
	}
	// The database owns archived, text_version and version for a new line.
	row, err := client.Source.Create().
		SetFileVersionID(page.Version.ID).
		SetProjectID(page.File.ProjectID).
		SetOrderKey(position).
		SetContent(value.Content).
		SetNillableX(value.X).
		SetNillableY(value.Y).
		SetNillablePositionType(value.PositionType).
		SetRequirement(value.Requirement).
		Save(ctx)
	if err != nil {
		return editing.Source{}, err
	}
	row, err = client.Source.Query().Where(source.IDEQ(row.ID)).Only(ctx)
	if err != nil {
		return editing.Source{}, err
	}
	stored := sourceValue(row)
	version := client.FileVersion.UpdateOneID(page.Version.ID).AddSourceSetVersion(1)
	if stored.Requirement == "required" {
		version = version.SetNoText(false)
	}
	if err := version.Exec(ctx); err != nil {
		return editing.Source{}, err
	}
	if err := w.recordSources(ctx, []editing.Source{stored}); err != nil {
		return editing.Source{}, err
	}
	return stored, nil
}

// TargetProject reports the chapter that owns one target inside the transaction.
func (w *documentWriter) TargetProject(ctx context.Context, targetID int64) (int64, error) {
	return targetProject(ctx, w.tx, targetID)
}

// LockComment locks one note.
func (w *documentWriter) LockComment(ctx context.Context, commentID int64) (editing.Comment, error) {
	row, err := postgres.ORM(w.tx).Comment.Query().Where(comment.IDEQ(commentID)).ForUpdate().Only(ctx)
	if err != nil {
		return editing.Comment{}, err
	}
	return commentValue(row), nil
}

// CreateComment appends one note; the database owns its timestamps and version.
func (w *documentWriter) CreateComment(ctx context.Context, source editing.Source, content string, targetID *int64, userID int64) (editing.Comment, error) {
	client := postgres.ORM(w.tx)
	row, err := client.Comment.Create().
		SetSourceID(source.ID).
		SetProjectID(source.ProjectID).
		SetNillableTargetID(targetID).
		SetContent(content).
		SetUserID(userID).
		Save(ctx)
	if err != nil {
		return editing.Comment{}, err
	}
	row, err = client.Comment.Query().Where(comment.IDEQ(row.ID)).Only(ctx)
	if err != nil {
		return editing.Comment{}, err
	}
	return commentValue(row), nil
}

// StoreComment removes one note or rewrites its content and lets the database stamp updated_at.
func (w *documentWriter) StoreComment(ctx context.Context, value editing.Comment, remove bool) (editing.Comment, error) {
	client := postgres.ORM(w.tx)
	if remove {
		if err := client.Comment.DeleteOneID(value.ID).Exec(ctx); err != nil {
			return editing.Comment{}, err
		}
		return value, nil
	}
	row, err := client.Comment.UpdateOneID(value.ID).
		SetContent(value.Content).
		Modify(func(b *entsql.UpdateBuilder) {
			b.Set(comment.FieldUpdatedAt, entsql.Expr("now()"))
		}).
		AddVersion(1).
		Save(ctx)
	if err != nil {
		return editing.Comment{}, err
	}
	return commentValue(row), nil
}

// Notify publishes one document notification inside this transaction.
func (w *documentWriter) Notify(ctx context.Context, projectID int64, objectID int64, kind string) error {
	return postgres.Notify(ctx, w.tx, projectID, objectID, kind)
}
