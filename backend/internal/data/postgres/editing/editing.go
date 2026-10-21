// Package editing implements page and text persistence behind the editing business ports.
package editing

import (
	"context"
	"errors"

	entsql "entgo.io/ent/dialect/sql"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"poncis/backend/internal/biz/editing"
	"poncis/backend/internal/data/postgres"
	"poncis/backend/internal/data/postgres/ent/translation"
	"poncis/backend/internal/data/postgres/ent/user"
)

type EditingRepository struct {
	db *pgxpool.Pool
}

type editingWriter struct {
	*PageLocks
	actorID    int64
	editorName string
}

var _ editing.Repository = (*EditingRepository)(nil)
var _ editing.Writer = (*editingWriter)(nil)

func NewEditingRepository(db *pgxpool.Pool) (*EditingRepository, error) {
	if db == nil {
		return nil, errors.New("editing repository requires a database pool")
	}
	return &EditingRepository{db: db}, nil
}

// Within owns one transaction with the shared helpers: one resolved actor, one commit, and a
// rollback with timeout on error or panic. Storage and business failures are classified here,
// once, at the outer boundary.
func (r *EditingRepository) Within(ctx context.Context, actorID int64, command func(editing.Writer) error) error {
	return postgres.StorageError(postgres.InTx(ctx, r.db, func(tx pgx.Tx) error {
		writer, err := newEditingWriter(ctx, tx, actorID)
		if err != nil {
			return err
		}
		return command(writer)
	}))
}

// newEditingWriter resolves the editing account once per transaction; attribution is then passed
// explicitly to every edit write, so this is not another authorization.
func newEditingWriter(ctx context.Context, tx pgx.Tx, actorID int64) (*editingWriter, error) {
	actor, err := postgres.ORM(tx).User.Query().Where(user.IDEQ(actorID)).Select(user.FieldName).Only(ctx)
	if err != nil {
		return nil, err
	}
	return &editingWriter{PageLocks: NewPageLocks(tx), actorID: actorID, editorName: actor.Name}, nil
}

// Store appends one saved translation record, keeps the five most recent records of that source and
// publishes the notification in the caller's transaction. Earlier records are never rewritten; the
// stored row is read back from the current projection so database defaults are reported.
func (w *editingWriter) Store(ctx context.Context, value editing.Translation) (editing.Translation, error) {
	createdBy := w.actorID
	if value.CreatedBy != nil {
		createdBy = *value.CreatedBy
	}
	client := postgres.ORM(w.tx)
	if err := client.Translation.Create().
		SetSourceID(value.SourceID).
		SetContent(value.Content).
		SetCreatedBy(createdBy).
		SetCreatorName(w.editorName).
		Exec(ctx); err != nil {
		return editing.Translation{}, err
	}
	if err := pruneTranslations(ctx, w.tx, value.SourceID); err != nil {
		return editing.Translation{}, err
	}
	stored, err := currentTranslation(ctx, w.tx, value.SourceID)
	if err != nil {
		return editing.Translation{}, err
	}
	if err = postgres.NotifyEdit(ctx, w.tx, w.actorID, stored.ProjectID, stored.ID, "page"); err != nil {
		return editing.Translation{}, err
	}
	return stored, nil
}

// pruneTranslations keeps the newest five saved records of one source; the remainder is history
// that the product does not retain. The structured subquery names the retained identities, so one
// delete removes the rest without reading them first.
func pruneTranslations(ctx context.Context, db postgres.DBTX, sourceID int64) error {
	keep := postgres.EntSelect(translation.Table, translation.FieldID).
		Where(entsql.EQ(translation.FieldSourceID, sourceID)).
		OrderBy(entsql.Desc(translation.FieldID)).
		Limit(5)
	_, err := postgres.ORM(db).Translation.Delete().
		Where(translation.SourceIDEQ(sourceID), func(s *entsql.Selector) {
			s.Where(entsql.NotIn(s.C(translation.FieldID), keep))
		}).
		Exec(ctx)
	return err
}
