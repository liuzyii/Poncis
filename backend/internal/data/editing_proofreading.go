package data

import (
	"context"

	entsql "entgo.io/ent/dialect/sql"

	"poncis/backend/internal/biz/editing"
	"poncis/backend/internal/data/ent/translation"
	"poncis/backend/internal/data/ent/translationhistory"
	"poncis/backend/internal/data/postgres"
)

// StoreProofreading writes only the proofreading fields: the text, its contributor and the
// ordinary update bylines belong to saving, not to confirming. The confirmation time comes from
// the database and is reported back, and the revision history and notification land with it.
func (w *editingWriter) StoreProofreading(ctx context.Context, value editing.Translation) (editing.Translation, error) {
	client := postgres.ORM(w.tx)
	update := client.Translation.UpdateOneID(value.ID).
		SetSelected(value.Selected).
		AddVersion(1)
	if value.SelectorID != nil {
		update = update.SetSelectorID(*value.SelectorID)
	} else {
		update = update.ClearSelectorID()
	}
	if value.Selected {
		update = update.Modify(func(b *entsql.UpdateBuilder) { b.Set(translation.FieldSelectedAt, entsql.Expr("now()")) })
	} else {
		update = update.ClearSelectedAt()
	}
	row, err := update.Save(ctx)
	if err != nil {
		return editing.Translation{}, err
	}
	stored := translationValue(row)
	if err = w.recordCurrentTranslation(ctx, stored); err != nil {
		return editing.Translation{}, err
	}
	return stored, nil
}

// HistoryContent reads one revision of one translation: both identifiers must match, so a history
// entry of another translation can never be restored through this command.
func (w *editingWriter) HistoryContent(ctx context.Context, translationID int64, historyID int64) (string, error) {
	row, err := postgres.ORM(w.tx).TranslationHistory.Query().
		Where(translationhistory.IDEQ(historyID), translationhistory.TranslationIDEQ(translationID)).
		Select(translationhistory.FieldContent).
		Only(ctx)
	if err != nil {
		return "", err
	}
	return row.Content, nil
}
