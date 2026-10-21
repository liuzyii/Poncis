package terminology

import (
	"context"

	"poncis/backend/internal/biz/terminology"
	"poncis/backend/internal/data/postgres"
	"poncis/backend/internal/data/postgres/ent/term"
)

// History reads every append-only record of the term's natural key, oldest first. Any record of
// the group names the same key, so an older identifier still answers with the shared history. The
// rows are the Term records themselves; there is no separate history table or projection.
func (r *TermRepository) History(ctx context.Context, id int64) ([]terminology.Revision, error) {
	client := postgres.ORM(r.db)
	located, err := client.Term.Query().Where(term.IDEQ(id)).Only(ctx)
	if err != nil {
		return nil, postgres.StorageError(err)
	}
	rows, err := client.Term.Query().
		Where(term.TermBaseIDEQ(located.TermBaseID), term.SourceEQ(located.Source)).
		Order(term.ByID()).
		All(ctx)
	if err != nil {
		return nil, postgres.StorageError(err)
	}
	values := make([]terminology.Revision, 0, len(rows))
	for _, row := range rows {
		values = append(values, revisionValue(row))
	}
	return values, nil
}
