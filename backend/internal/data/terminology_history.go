package data

import (
	"context"

	"poncis/backend/internal/biz/terminology"
	"poncis/backend/internal/data/ent/termhistory"
	"poncis/backend/internal/data/postgres"
)

// History reads the database's retained snapshots in their write order. Retention
// belongs to the database trigger, so the reader does not hide excess rows.
func (r *TermRepository) History(ctx context.Context, id int64) ([]terminology.Revision, error) {
	rows, err := postgres.ORM(r.db).TermHistory.Query().
		Where(termhistory.TermIDEQ(id)).
		Order(termhistory.ByID()).
		All(ctx)
	if err != nil {
		return nil, storageError(err)
	}
	values := make([]terminology.Revision, 0, len(rows))
	for _, row := range rows {
		values = append(values, terminology.Revision{
			ID: row.ID, TermID: row.TermID,
			Source: row.Source, Target: row.Target, Tip: row.Tip,
			EditorName: row.EditorName, Version: row.TermVersion, RecordedAt: row.RecordedAt,
		})
	}
	return values, nil
}

// recordHistory is shared by manual writes and automation's bound term writer.
// The snapshot and term commit or roll back in the same transaction.
func (w *termWriter) recordHistory(ctx context.Context, term terminology.Term) error {
	return postgres.ORM(w.tx).TermHistory.Create().
		SetTermID(term.ID).
		SetSource(term.Source).
		SetTarget(term.Target).
		SetTip(term.Tip).
		SetEditorName(term.LastEditorName).
		SetTermVersion(term.Version).
		Exec(ctx)
}
