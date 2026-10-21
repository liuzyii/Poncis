package editing

import (
	"context"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/jackc/pgx/v5"

	"poncis/backend/internal/biz/editing"
	"poncis/backend/internal/data/postgres"
	entmodel "poncis/backend/internal/data/postgres/ent"
	"poncis/backend/internal/data/postgres/ent/asset"
	"poncis/backend/internal/data/postgres/ent/comment"
	"poncis/backend/internal/data/postgres/ent/commentdetail"
	"poncis/backend/internal/data/postgres/ent/currentproof"
	"poncis/backend/internal/data/postgres/ent/currenttranslation"
	"poncis/backend/internal/data/postgres/ent/page"
	entproject "poncis/backend/internal/data/postgres/ent/project"
	"poncis/backend/internal/data/postgres/ent/source"
	"poncis/backend/internal/data/postgres/ent/sourcedetail"
)

type documentWriter struct{ *editingWriter }

var _ editing.DocumentRepository = (*EditingRepository)(nil)
var _ editing.DocumentWriter = (*documentWriter)(nil)

// PageValue projects the business fields of one page; the page owns only its image and label.
func PageValue(row *entmodel.Page) editing.Page {
	return editing.Page{
		ID:          row.ID,
		ProjectID:   row.ProjectID,
		Name:        row.Name,
		DisplayName: row.DisplayName,
		Kind:        row.Kind,
		AssetID:     row.AssetID,
		OrderKey:    row.OrderKey,
	}
}

// commentValue projects one note; the author keeps its actual absence and stored milliseconds
// become times only here, at the persistence boundary. The project comes from the detail view.
func commentValue(row *entmodel.CommentDetail) editing.Comment {
	return editing.Comment{
		ID:        row.ID,
		SourceID:  row.SourceID,
		ProjectID: row.ProjectID,
		Content:   row.Content,
		UserID:    row.UserID,
		CreatedAt: postgres.Time(row.CreatedAt),
		Version:   row.Version,
	}
}

// WithinDocument owns one document transaction with the shared helpers: attribution binding (which
// validates the actor id), one commit, and a rollback with timeout on error or panic. Storage and
// business failures are classified here, once, at the outer boundary.
func (r *EditingRepository) WithinDocument(ctx context.Context, actorID int64, command func(editing.DocumentWriter) error) error {
	return postgres.StorageError(postgres.InTx(ctx, r.db, func(tx pgx.Tx) error {
		writer, err := newEditingWriter(ctx, tx, actorID)
		if err != nil {
			return err
		}
		return command(&documentWriter{writer})
	}))
}

// Pages lists a chapter's pages in their recorded order; pages are flat, not a folder tree.
func (r *EditingRepository) Pages(ctx context.Context, projectID int64) ([]editing.Page, error) {
	rows, err := postgres.ORM(r.db).Page.Query().
		Where(page.ProjectIDEQ(projectID)).
		Order(page.ByOrderKey(), page.ByID()).
		All(ctx)
	if err != nil {
		return nil, postgres.StorageError(err)
	}
	values := make([]editing.Page, 0, len(rows))
	for _, row := range rows {
		values = append(values, PageValue(row))
	}
	return values, nil
}

// Page reads one page.
func (r *EditingRepository) Page(ctx context.Context, id int64) (editing.Page, error) {
	row, err := postgres.ORM(r.db).Page.Query().Where(page.IDEQ(id)).Only(ctx)
	if err != nil {
		return editing.Page{}, postgres.StorageError(err)
	}
	return PageValue(row), nil
}

// PageSources lists one page's lines in reading order.
func (r *EditingRepository) PageSources(ctx context.Context, pageID int64) ([]editing.Source, error) {
	var values []editing.Source
	err := pgx.BeginTxFunc(ctx, r.db, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var err error
		values, err = ReadPageSources(ctx, tx, pageID)
		return err
	})
	return values, postgres.StorageError(err)
}

// readPageSources reads one page's lines and mounts their newest saved texts. The page detail is
// assembled from two batched projections, never one query per entry.
func ReadPageSources(ctx context.Context, db postgres.DBTX, pageID int64) ([]editing.Source, error) {
	rows, err := postgres.ORM(db).SourceDetail.Query().
		Where(sourcedetail.PageIDEQ(pageID)).
		Order(sourcedetail.ByOrder(), sourcedetail.ByID()).
		All(ctx)
	if err != nil {
		return nil, err
	}
	values := make([]editing.Source, 0, len(rows))
	for _, row := range rows {
		values = append(values, sourceValue(row))
	}
	if err = attachCurrentTexts(ctx, db, values); err != nil {
		return nil, err
	}
	return values, nil
}

// Comments lists one line's notes in creation order.
func (r *EditingRepository) Comments(ctx context.Context, sourceID int64) ([]editing.Comment, error) {
	rows, err := postgres.ORM(r.db).CommentDetail.Query().
		Where(commentdetail.SourceIDEQ(sourceID)).
		Order(commentdetail.ByCreatedAt(), commentdetail.ByID()).
		All(ctx)
	if err != nil {
		return nil, postgres.StorageError(err)
	}
	values := make([]editing.Comment, 0, len(rows))
	for _, row := range rows {
		values = append(values, commentValue(row))
	}
	return values, nil
}

// Comment reads one note.
func (r *EditingRepository) Comment(ctx context.Context, id int64) (editing.Comment, error) {
	row, err := postgres.ORM(r.db).CommentDetail.Query().Where(commentdetail.IDEQ(id)).Only(ctx)
	if err != nil {
		return editing.Comment{}, postgres.StorageError(err)
	}
	return commentValue(row), nil
}

// Progress counts the chapter's required lines, optionally scoped to one page. A text page's blank
// line is a separator; every other line is required. All three counts come from one aggregate
// statement, so no page or line is read individually.
func (r *EditingRepository) Progress(ctx context.Context, in editing.ProgressQuery) (editing.Progress, error) {
	detailTable := entsql.Table(sourcedetail.Table).As("sd")
	detailTable.SetDialect(dialect.Postgres)
	pageTable := entsql.Table(page.Table).As("p")
	pageTable.SetDialect(dialect.Postgres)
	translationTable := entsql.Table(currenttranslation.Table)
	proofTable := entsql.Table(currentproof.Table)
	translated := postgres.EntSelect(currenttranslation.Table, translationTable.C(currenttranslation.FieldID))
	translated.Where(entsql.ColumnsEQ(
		translationTable.C(currenttranslation.FieldSourceID), detailTable.C(sourcedetail.FieldID)))
	translated.Where(entsql.NEQ(translationTable.C(currenttranslation.FieldContent), ""))
	proofread := postgres.EntSelect(currentproof.Table, proofTable.C(currentproof.FieldID))
	proofread.Where(entsql.ColumnsEQ(
		proofTable.C(currentproof.FieldSourceID), detailTable.C(sourcedetail.FieldID)))
	proofread.Where(entsql.NEQ(proofTable.C(currentproof.FieldContent), ""))
	query := entsql.Dialect(dialect.Postgres).Select()
	query.From(detailTable)
	query.Join(pageTable).OnP(entsql.ColumnsEQ(
		pageTable.C(page.FieldID), detailTable.C(sourcedetail.FieldPageID)))
	query.Where(entsql.EQ(pageTable.C(page.FieldProjectID), in.ProjectID))
	query.Where(entsql.EQ(detailTable.C(sourcedetail.FieldRequirement), "required"))
	if in.PageID != nil {
		query.Where(entsql.EQ(pageTable.C(page.FieldID), *in.PageID))
	}
	query.AppendSelectExprAs(postgres.Call(postgres.Count), "required_count")
	query.AppendSelectExprAs(postgres.Filter(postgres.Call(postgres.Count), entsql.Exists(translated)), "translated_count")
	query.AppendSelectExprAs(postgres.Filter(postgres.Call(postgres.Count), entsql.Exists(proofread)), "proofread_count")
	row, err := postgres.EntOne[editing.Progress](ctx, r.db, query)
	if err != nil {
		return editing.Progress{}, postgres.StorageError(err)
	}
	return row, nil
}

// LockChapter serializes structural document changes before page locks and returns whether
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
	reference.ProjectID = row.ProjectID
	return reference, nil
}

// PageCount observes capacity while the caller holds the project's structural lock.
func (w *documentWriter) PageCount(ctx context.Context, projectID int64) (int, error) {
	return postgres.ORM(w.tx).Page.Query().
		Where(page.ProjectIDEQ(projectID), page.KindIn("image", "text")).
		Count(ctx)
}

// CreatePage writes one page; the database owns identity and order.
func (w *documentWriter) CreatePage(ctx context.Context, draft editing.PageDraft) (editing.Page, error) {
	client := postgres.ORM(w.tx)
	row, err := client.Page.Create().
		SetProjectID(draft.ProjectID).
		SetName(draft.Name).
		SetDisplayName(draft.DisplayName).
		SetKind(draft.Kind).
		SetOrderKey(draft.OrderKey).
		Save(ctx)
	if err != nil {
		return editing.Page{}, err
	}
	row, err = client.Page.Query().Where(page.IDEQ(row.ID)).Only(ctx)
	if err != nil {
		return editing.Page{}, err
	}
	return PageValue(row), nil
}

// StorePage writes the editable title and order, preserving the original filename and image.
func (w *documentWriter) StorePage(ctx context.Context, value editing.Page) (editing.Page, error) {
	row, err := postgres.ORM(w.tx).Page.UpdateOneID(value.ID).
		SetDisplayName(value.DisplayName).
		SetOrderKey(value.OrderKey).
		Save(ctx)
	if err != nil {
		return editing.Page{}, err
	}
	return PageValue(row), nil
}

// ReplacePageAsset changes only the locked page's image. Its lines and all dependent records
// retain their identities; the page keeps its display name.
func (w *documentWriter) ReplacePageAsset(ctx context.Context, state editing.PageState, original editing.AssetReference) (editing.Page, error) {
	row, err := postgres.ORM(w.tx).Page.UpdateOneID(state.Page.ID).
		SetAssetID(original.ID).
		SetName(original.Name).
		Save(ctx)
	if err != nil {
		return editing.Page{}, err
	}
	return PageValue(row), nil
}

// PageSources returns and locks the complete live set after its owning page has been locked, and
// mounts the newest saved texts with the same batched projections used by page details. The detail
// view is read after the physical rows are locked; a view itself cannot take row locks.
func (w *editingWriter) PageSources(ctx context.Context, pageID int64) ([]editing.Source, error) {
	client := postgres.ORM(w.tx)
	if _, err := client.Source.Query().
		Where(source.PageIDEQ(pageID)).
		ForUpdate().IDs(ctx); err != nil {
		return nil, err
	}
	rows, err := client.SourceDetail.Query().
		Where(sourcedetail.PageIDEQ(pageID)).
		Order(sourcedetail.ByOrder(), sourcedetail.ByID()).
		All(ctx)
	if err != nil {
		return nil, err
	}
	values := make([]editing.Source, 0, len(rows))
	for _, row := range rows {
		values = append(values, sourceValue(row))
	}
	if err = attachCurrentTexts(ctx, w.tx, values); err != nil {
		return nil, err
	}
	return values, nil
}

// CreateSource inserts one line on a locked page. Its final place in the complete source layout
// is settled by the caller within this transaction.
func (w *documentWriter) CreateSource(ctx context.Context, state editing.PageState, value editing.Source) (editing.Source, error) {
	client := postgres.ORM(w.tx)
	row, err := client.Source.Create().
		SetPageID(state.Page.ID).
		SetOrder(value.Order).
		SetRaw(value.Raw).
		SetNillableX(value.X).
		SetNillableY(value.Y).
		SetNillablePositionType(value.PositionType).
		Save(ctx)
	if err != nil {
		return editing.Source{}, err
	}
	detail, err := client.SourceDetail.Query().Where(sourcedetail.IDEQ(row.ID)).Only(ctx)
	if err != nil {
		return editing.Source{}, err
	}
	return sourceValue(detail), nil
}

// LockComment locks one note; the detail projection is read afterwards for derived ownership.
func (w *documentWriter) LockComment(ctx context.Context, commentID int64) (editing.Comment, error) {
	client := postgres.ORM(w.tx)
	if _, err := client.Comment.Query().Where(comment.IDEQ(commentID)).ForUpdate().IDs(ctx); err != nil {
		return editing.Comment{}, err
	}
	row, err := client.CommentDetail.Query().Where(commentdetail.IDEQ(commentID)).Only(ctx)
	if err != nil {
		return editing.Comment{}, err
	}
	return commentValue(row), nil
}

// CreateComment appends one note; the database owns its creation time and version. The project is
// derived from the owning page and never stored on the note.
func (w *documentWriter) CreateComment(ctx context.Context, sourceValueIn editing.Source, content string, userID int64) (editing.Comment, error) {
	client := postgres.ORM(w.tx)
	row, err := client.Comment.Create().
		SetSourceID(sourceValueIn.ID).
		SetContent(content).
		SetUserID(userID).
		Save(ctx)
	if err != nil {
		return editing.Comment{}, err
	}
	detail, err := client.CommentDetail.Query().Where(commentdetail.IDEQ(row.ID)).Only(ctx)
	if err != nil {
		return editing.Comment{}, err
	}
	return commentValue(detail), nil
}

// StoreComment removes one note or rewrites its content and advances its version.
func (w *documentWriter) StoreComment(ctx context.Context, value editing.Comment, remove bool) (editing.Comment, error) {
	client := postgres.ORM(w.tx)
	if remove {
		if err := client.Comment.DeleteOneID(value.ID).Exec(ctx); err != nil {
			return editing.Comment{}, err
		}
		return value, nil
	}
	if _, err := client.Comment.UpdateOneID(value.ID).
		SetContent(value.Content).
		AddVersion(1).
		Save(ctx); err != nil {
		return editing.Comment{}, err
	}
	detail, err := client.CommentDetail.Query().Where(commentdetail.IDEQ(value.ID)).Only(ctx)
	if err != nil {
		return editing.Comment{}, err
	}
	return commentValue(detail), nil
}

// Notify publishes one document notification inside this transaction and credits the editing
// account of this transaction with the edit.
func (w *documentWriter) Notify(ctx context.Context, projectID int64, objectID int64, kind string) error {
	switch kind {
	case "source", "translation", "comment":
		kind = "page"
	}
	return postgres.NotifyEdit(ctx, w.tx, w.actorID, projectID, objectID, kind)
}

func (r *EditingRepository) PageDetails(ctx context.Context, id int64) (editing.PageDetails, error) {
	var value editing.PageDetails
	err := pgx.BeginTxFunc(ctx, r.db, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		row, err := postgres.ORM(tx).Page.Query().Where(page.IDEQ(id)).Only(ctx)
		if err != nil {
			return err
		}
		value.Page = PageValue(row)
		value.Sources, err = ReadPageSources(ctx, tx, id)
		return err
	})
	return value, postgres.StorageError(err)
}
