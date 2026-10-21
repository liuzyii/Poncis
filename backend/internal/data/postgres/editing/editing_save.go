package editing

import (
	"context"

	"github.com/jackc/pgx/v5"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/editing"
	"poncis/backend/internal/data/postgres"
	"poncis/backend/internal/data/postgres/ent/page"
	"poncis/backend/internal/data/postgres/ent/sourcedetail"
)

var _ editing.SaveRepository = (*EditingRepository)(nil)
var _ editing.SaveWriter = (*documentWriter)(nil)

// WithinSave runs one ordinary save in one transaction. Every click is a new command: it never
// replays a frozen body and always appends only the changed records.
func (r *EditingRepository) WithinSave(ctx context.Context, actorID int64, in editing.SaveCommand, command func(editing.SaveWriter) (editing.SaveResult, error)) (editing.SaveResult, error) {
	var result editing.SaveResult
	err := postgres.InTx(ctx, r.db, func(tx pgx.Tx) error {
		writer, err := newEditingWriter(ctx, tx, actorID)
		if err != nil {
			return err
		}
		w := &documentWriter{writer}
		archived, err := w.LockChapter(ctx, in.ProjectID)
		if err != nil {
			return err
		}
		if archived {
			return &biz.Error{Code: biz.CodeConflict, Message: "Project is archived"}
		}
		if err := validateSaveIdentities(ctx, tx, in); err != nil {
			return err
		}
		result, err = command(w)
		return err
	})
	return result, postgres.StorageError(err)
}

// Verify identities before taking any client-selected page/source locks. A bad
// cross-project payload must never acquire the other project's write locks.
// Identities are checked before any lock is taken, so a bad payload cannot block another project.
func validateSaveIdentities(ctx context.Context, tx pgx.Tx, in editing.SaveCommand) error {
	client := postgres.ORM(tx)
	pages, ids := make([]int64, 0, len(in.Pages)), []int64{}
	expected := map[int64]int64{}
	for _, editPage := range in.Pages {
		pages = append(pages, editPage.PageID)
		for _, entry := range editPage.Entries {
			if entry.SourceID != 0 {
				ids = append(ids, entry.SourceID)
				expected[entry.SourceID] = editPage.PageID
			}
		}
	}
	count, err := client.Page.Query().
		Where(page.ProjectIDEQ(in.ProjectID), page.IDIn(pages...)).
		Count(ctx)
	if err != nil {
		return err
	}
	if count != len(pages) {
		return postgres.ErrInvalid("Page does not belong to this project")
	}
	// Only the identity pair is needed for this validation; raw text, coordinates and derived
	// requirement are not read back here.
	var rows []struct {
		ID     int64 `json:"id"`
		PageID int64 `json:"page_id"`
	}
	if err = client.SourceDetail.Query().
		Where(sourcedetail.ProjectIDEQ(in.ProjectID), sourcedetail.IDIn(ids...)).
		Select(sourcedetail.FieldID, sourcedetail.FieldPageID).
		Scan(ctx, &rows); err != nil {
		return err
	}
	if len(rows) != len(ids) {
		return postgres.ErrInvalid("Entry does not belong to this page")
	}
	for _, row := range rows {
		if expected[row.ID] != row.PageID {
			return postgres.ErrInvalid("Entry does not belong to this page")
		}
	}
	return nil
}
