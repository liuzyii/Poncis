// Package data implements the backend's business-owned persistence interfaces.
package data

import (
	"context"
	"errors"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"poncis/backend/internal/biz/editing"
	entmodel "poncis/backend/internal/data/ent"
	"poncis/backend/internal/data/ent/translation"
	"poncis/backend/internal/data/ent/translationhistory"
	"poncis/backend/internal/data/ent/user"
	"poncis/backend/internal/data/postgres"
)

type EditingRepository struct {
	db *pgxpool.Pool
}

type editingWriter struct {
	tx         pgx.Tx
	actorID    int64
	editorName string
	projects   map[int64]bool
}

var _ editing.Repository = (*EditingRepository)(nil)
var _ editing.Writer = (*editingWriter)(nil)

func NewEditingRepository(db *pgxpool.Pool) (*EditingRepository, error) {
	if db == nil {
		return nil, errors.New("editing repository requires a database pool")
	}
	return &EditingRepository{db: db}, nil
}

// Within owns one transaction with the shared helpers: attribution binding (which validates the
// actor id), one commit, and a rollback with timeout on error or panic. Storage and business
// failures are classified here, once, at the outer boundary.
func (r *EditingRepository) Within(ctx context.Context, actorID int64, command func(editing.Writer) error) error {
	return storageError(postgres.InTx(ctx, r.db, func(tx pgx.Tx) error {
		writer, err := newEditingWriter(ctx, tx, actorID)
		if err != nil {
			return err
		}
		return command(writer)
	}))
}

// newEditingWriter captures attribution once per transaction; this is not another authorization.
func newEditingWriter(ctx context.Context, tx pgx.Tx, actorID int64) (*editingWriter, error) {
	if err := postgres.BindEditActor(ctx, tx, actorID); err != nil {
		return nil, err
	}
	actor, err := postgres.ORM(tx).User.Query().Where(user.IDEQ(actorID)).Select(user.FieldName).Only(ctx)
	if err != nil {
		return nil, err
	}
	return &editingWriter{tx: tx, actorID: actorID, editorName: actor.Name, projects: make(map[int64]bool)}, nil
}

func (w *editingWriter) LoadForSource(ctx context.Context, sourceID int64, targetID int64) (editing.Pair, error) {
	state, err := w.lockSource(ctx, sourceID)
	if err != nil {
		return editing.Pair{}, err
	}
	return w.loadCurrent(ctx, state, targetID)
}

// LoadForTranslation resolves the page identity first, then shares the same locked load, so the
// lock order stays project → file → file_version → source; a translation is never locked first.
func (w *editingWriter) LoadForTranslation(ctx context.Context, translationID int64) (editing.Pair, error) {
	identity, err := postgres.ORM(w.tx).Translation.Query().
		Where(translation.IDEQ(translationID)).
		Select(translation.FieldSourceID, translation.FieldTargetID).
		Only(ctx)
	if err != nil {
		return editing.Pair{}, err
	}
	state, err := w.lockSource(ctx, identity.SourceID)
	if err != nil {
		return editing.Pair{}, err
	}
	return w.loadCurrent(ctx, state, identity.TargetID)
}

// lockSource serializes project, page, version and original text in one fixed order, then projects only
// what a translation save needs.
func (w *editingWriter) lockSource(ctx context.Context, sourceID int64) (editing.SourceState, error) {
	var state editing.SourceState
	row, page, err := w.lockSourcePage(ctx, sourceID)
	if err != nil {
		return state, err
	}
	state.ID = row.ID
	state.ProjectID = row.ProjectID
	state.FileVersionID = row.FileVersionID
	state.TextVersion = row.TextVersion
	state.Archived = row.Archived
	state.FileArchived = page.File.Archived || page.AncestorsArchived
	state.CurrentVersion = page.File.ActiveVersionID != nil && *page.File.ActiveVersionID == row.FileVersionID
	return state, nil
}

// loadCurrent resolves the target and the optional current translation. An absent translation is
// an empty row, which is different from a translation whose content is empty, so the missing case
// is answered here rather than passed to the error boundary.
func (w *editingWriter) loadCurrent(ctx context.Context, state editing.SourceState, targetID int64) (editing.Pair, error) {
	pair := editing.Pair{Source: state, TargetID: targetID}
	client := postgres.ORM(w.tx)
	projectID, err := targetProject(ctx, w.tx, targetID)
	if err != nil {
		return pair, err
	}
	pair.TargetProjectID = projectID
	current, err := client.Translation.Query().
		Where(translation.SourceIDEQ(state.ID), translation.TargetIDEQ(targetID)).
		ForUpdate().
		Only(ctx)
	if err != nil {
		if entmodel.IsNotFound(err) {
			return pair, nil
		}
		return pair, err
	}
	pair.Current = translationValue(current)
	pair.Exists = true
	return pair, nil
}

// Store writes the shared current row, its immutable history entry and the project notification
// in the caller's transaction, then reads the row back so database defaults are reported.
func (w *editingWriter) Store(ctx context.Context, value editing.Translation) (editing.Translation, error) {
	client := postgres.ORM(w.tx)
	var row *entmodel.Translation
	var err error
	if value.ID == 0 {
		row, err = client.Translation.Create().
			SetProjectID(value.ProjectID).
			SetSourceID(value.SourceID).
			SetTargetID(value.TargetID).
			SetContributorID(value.ContributorID).
			SetContent(value.Content).
			SetSourceTextVersion(value.SourceTextVersion).
			SetNillableUpdatedBy(value.UpdatedBy).
			Save(ctx)
	} else {
		// The stored row owns its version: an edit advances it in the database, never in the entmodel.
		update := client.Translation.UpdateOneID(value.ID).
			SetContent(value.Content).
			SetSourceTextVersion(value.SourceTextVersion).
			SetSelected(value.Selected).
			SetNillableUpdatedBy(value.UpdatedBy).
			AddVersion(1).
			Modify(func(b *entsql.UpdateBuilder) { b.Set(translation.FieldUpdatedAt, entsql.Expr("now()")) })
		// A cleared proofread mark must write NULL rather than keep the previous selector.
		if value.SelectorID != nil {
			update = update.SetSelectorID(*value.SelectorID)
		} else {
			update = update.ClearSelectorID()
		}
		if value.SelectedAt != nil {
			update = update.SetSelectedAt(*value.SelectedAt)
		} else {
			update = update.ClearSelectedAt()
		}
		row, err = update.Save(ctx)
	}
	if err != nil {
		return editing.Translation{}, err
	}
	if value.ID == 0 {
		row, err = client.Translation.Query().Where(translation.IDEQ(row.ID)).Only(ctx)
		if err != nil {
			return editing.Translation{}, err
		}
	}
	stored := translationValue(row)
	if err = w.recordCurrentTranslation(ctx, stored); err != nil {
		return editing.Translation{}, err
	}
	return stored, nil
}

// recordCurrentTranslation persists the revision and its notification together.
func (w *editingWriter) recordCurrentTranslation(ctx context.Context, value editing.Translation) error {
	if err := recordTranslation(ctx, w.tx, value, w.editorName); err != nil {
		return err
	}
	return postgres.Notify(ctx, w.tx, value.ProjectID, value.ID, "translation")
}

// recordTranslation appends one immutable revision; occurred_at is the database clock.
func recordTranslation(ctx context.Context, tx pgx.Tx, value editing.Translation, editorName string) error {
	insert := entsql.Dialect(dialect.Postgres).Insert(translationhistory.Table).
		Columns(
			translationhistory.FieldTranslationID, translationhistory.FieldContent,
			translationhistory.FieldSelected, translationhistory.FieldTranslationVersion,
			translationhistory.FieldEditorName, translationhistory.FieldOccurredAt,
		)
	insert.Values(value.ID, value.Content, value.Selected, value.Version, editorName, entsql.Expr("now()"))
	_, err := postgres.EntExec(ctx, tx, insert)
	return err
}

func translationValue(row *entmodel.Translation) editing.Translation {
	return editing.Translation{
		ID:                row.ID,
		ProjectID:         row.ProjectID,
		SourceID:          row.SourceID,
		TargetID:          row.TargetID,
		ContributorID:     row.ContributorID,
		Content:           row.Content,
		Selected:          row.Selected,
		SelectorID:        row.SelectorID,
		SelectedAt:        row.SelectedAt,
		SourceTextVersion: row.SourceTextVersion,
		Version:           row.Version,
		UpdatedBy:         row.UpdatedBy,
		CreatedAt:         row.CreatedAt,
		UpdatedAt:         row.UpdatedAt,
	}
}
