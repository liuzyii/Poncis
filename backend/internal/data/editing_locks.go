package data

import (
	"context"

	"github.com/jackc/pgx/v5"

	"poncis/backend/internal/biz/editing"
	entmodel "poncis/backend/internal/data/ent"
	"poncis/backend/internal/data/ent/file"
	"poncis/backend/internal/data/ent/fileversion"
	entproject "poncis/backend/internal/data/ent/project"
	"poncis/backend/internal/data/ent/source"
	"poncis/backend/internal/data/postgres"
)

// Every document command takes locks through this pipeline: project → file → version → source.
// Identity lookups are unlocked; callers receive current facts only after the owning rows are held.
// No mutable page/source projection is cached across commands within the transaction.
func (w *editingWriter) lockSourcePage(ctx context.Context, sourceID int64) (*entmodel.Source, editing.PageState, error) {
	client := postgres.ORM(w.tx)
	located, err := client.Source.Query().Where(source.IDEQ(sourceID)).
		Select(source.FieldFileVersionID).Only(ctx)
	if err != nil {
		return nil, editing.PageState{}, err
	}
	page, err := w.LockPage(ctx, located.FileVersionID)
	if err != nil {
		return nil, editing.PageState{}, err
	}
	row, err := client.Source.Query().Where(source.IDEQ(sourceID)).ForUpdate().Only(ctx)
	return row, page, err
}

// lockProject caches only the write state protected by a held project lock. Structural commands
// can install their stronger lock with rememberProject before entering this same pipeline.
func (w *editingWriter) lockProject(ctx context.Context, projectID int64) (bool, error) {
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

func (w *editingWriter) rememberProject(projectID int64, archived bool) {
	w.projects[projectID] = archived
}

// LockFile is shared by source editing, page management and accepted automation work.
func (w *editingWriter) LockFile(ctx context.Context, fileID int64) (editing.FileState, error) {
	owner, err := postgres.ORM(w.tx).File.Query().Where(file.IDEQ(fileID)).Select(file.FieldProjectID).Only(ctx)
	if err != nil {
		return editing.FileState{}, err
	}
	return w.lockFile(ctx, fileID, owner.ProjectID)
}

// lockFile also accepts the immutable owner already resolved by a version lookup, avoiding
// another identity query when the command enters through a page or an original text line.
func (w *editingWriter) lockFile(ctx context.Context, fileID, projectID int64) (editing.FileState, error) {
	archived, err := w.lockProject(ctx, projectID)
	if err != nil {
		return editing.FileState{}, err
	}
	row, err := postgres.ORM(w.tx).File.Query().Where(file.IDEQ(fileID)).ForUpdate().Only(ctx)
	if err != nil {
		return editing.FileState{}, err
	}
	hidden, err := ancestorsArchived(ctx, w.tx, fileID)
	if err != nil {
		return editing.FileState{}, err
	}
	return editing.FileState{File: fileValue(row), AncestorsArchived: archived || hidden}, nil
}

// LockPage takes the owning file lock before the version lock, including historical versions.
func (w *editingWriter) LockPage(ctx context.Context, versionID int64) (editing.PageState, error) {
	client := postgres.ORM(w.tx)
	owner, err := client.FileVersion.Query().Where(fileversion.IDEQ(versionID)).
		Select(fileversion.FieldFileID, fileversion.FieldProjectID).Only(ctx)
	if err != nil {
		return editing.PageState{}, err
	}
	state, err := w.lockFile(ctx, owner.FileID, owner.ProjectID)
	if err != nil {
		return editing.PageState{}, err
	}
	page, err := client.FileVersion.Query().Where(fileversion.IDEQ(versionID)).ForUpdate().Only(ctx)
	if err != nil {
		return editing.PageState{}, err
	}
	return editing.PageState{FileState: state, Version: versionValue(page)}, nil
}

func ancestorsArchived(ctx context.Context, tx pgx.Tx, fileID int64) (bool, error) {
	var hidden bool
	err := tx.QueryRow(ctx, `WITH RECURSIVE parents AS(SELECT id,parent_id,archived FROM files WHERE id=$1 UNION ALL SELECT f.id,f.parent_id,f.archived FROM files f JOIN parents p ON p.parent_id=f.id) SELECT bool_or(archived) FROM parents`, fileID).Scan(&hidden)
	return hidden, err
}
