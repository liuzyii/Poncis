package editing

import (
	"context"

	"github.com/jackc/pgx/v5"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/editing"
	"poncis/backend/internal/data/postgres"
	entmodel "poncis/backend/internal/data/postgres/ent"
	"poncis/backend/internal/data/postgres/ent/page"
	entproject "poncis/backend/internal/data/postgres/ent/project"
	"poncis/backend/internal/data/postgres/ent/source"
)

// PageLocks shares the project → page lock order without granting document-editing capabilities.
type PageLocks struct {
	tx       pgx.Tx
	projects map[int64]bool
}

func NewPageLocks(tx pgx.Tx) *PageLocks {
	return &PageLocks{tx: tx, projects: make(map[int64]bool)}
}

// Every document command takes locks through this pipeline: project → page → source.
// Identity lookups are unlocked; callers receive current facts only after the owning rows are held.
// No mutable page/source projection is cached across commands within the transaction.
func (w *editingWriter) lockSourcePage(ctx context.Context, sourceID int64) (*entmodel.Source, editing.PageState, error) {
	client := postgres.ORM(w.tx)
	located, err := client.Source.Query().Where(source.IDEQ(sourceID)).
		Select(source.FieldPageID).Only(ctx)
	if err != nil {
		return nil, editing.PageState{}, err
	}
	state, err := w.LockPage(ctx, located.PageID)
	if err != nil {
		return nil, editing.PageState{}, err
	}
	row, err := client.Source.Query().Where(source.IDEQ(sourceID)).ForUpdate().Only(ctx)
	return row, state, err
}

// LockProject caches only the write state protected by a held project lock. Structural commands
// can install their stronger lock with rememberProject before entering this same pipeline.
func (w *PageLocks) LockProject(ctx context.Context, projectID int64) (bool, error) {
	if archived, held := w.projects[projectID]; held {
		return archived, nil
	}
	row, err := postgres.ORM(w.tx).Project.Query().Where(entproject.IDEQ(projectID)).
		Select(entproject.FieldStatus).ForShare().Only(ctx)
	if err != nil {
		return false, err
	}
	w.rememberProject(projectID, row.Status == "archived")
	return row.Status == "archived", nil
}

func (w *PageLocks) rememberProject(projectID int64, archived bool) {
	w.projects[projectID] = archived
}

// LockPage is shared by source editing, page management and accepted automation work.
// The page lock is also the unit of source-set consistency.
func (w *PageLocks) LockPage(ctx context.Context, pageID int64) (editing.PageState, error) {
	owner, err := postgres.ORM(w.tx).Page.Query().Where(page.IDEQ(pageID)).Select(page.FieldProjectID).Only(ctx)
	if err != nil {
		return editing.PageState{}, err
	}
	archived, err := w.LockProject(ctx, owner.ProjectID)
	if err != nil {
		return editing.PageState{}, err
	}
	row, err := postgres.ORM(w.tx).Page.Query().Where(page.IDEQ(pageID)).ForUpdate().Only(ctx)
	if err != nil {
		return editing.PageState{}, err
	}
	return editing.PageState{Page: PageValue(row), ProjectArchived: archived}, nil
}

func (w *PageLocks) RequireWritableProject(ctx context.Context, projectID int64) error {
	archived, err := w.LockProject(ctx, projectID)
	if err != nil {
		return err
	}
	if archived {
		return &biz.Error{Code: biz.CodeConflict, Message: "Project is archived"}
	}
	return nil
}
