package data

import (
	"context"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/jackc/pgx/v5"

	"poncis/backend/internal/biz/project"
	entproject "poncis/backend/internal/data/ent/project"
	"poncis/backend/internal/data/ent/projectdetail"
	"poncis/backend/internal/data/ent/projectset"
	"poncis/backend/internal/data/ent/projecttag"
	"poncis/backend/internal/data/ent/target"
	"poncis/backend/internal/data/ent/targetdetail"
	"poncis/backend/internal/data/ent/term"
	"poncis/backend/internal/data/ent/termbase"
	"poncis/backend/internal/data/postgres"
)

type workWriter struct {
	tx    pgx.Tx
	value project.Work
}
type chapterWriter struct {
	tx    pgx.Tx
	value project.Chapter
}
type targetWriter struct {
	tx    pgx.Tx
	value project.Target
}

var _ project.ConfigRepository = (*ProjectRepository)(nil)
var _ project.WorkWriter = (*workWriter)(nil)
var _ project.ChapterWriter = (*chapterWriter)(nil)
var _ project.TargetWriter = (*targetWriter)(nil)

func (w *workWriter) Work() project.Work          { return w.value }
func (w *chapterWriter) Chapter() project.Chapter { return w.value }
func (w *targetWriter) Target() project.Target    { return w.value }

// HasContent reports whether anything already depends on this work: any project of it, or any term
// of the one shared bank that belongs to it.
func (w *workWriter) HasContent(ctx context.Context) (bool, error) {
	client := postgres.ORM(w.tx)
	projects, err := client.Project.Query().Where(entproject.ProjectSetIDEQ(w.value.ID)).Exist(ctx)
	if err != nil {
		return false, err
	}
	if projects {
		return true, nil
	}
	base, err := client.TermBase.Query().
		Where(termbase.ProjectSetIDEQ(w.value.ID)).
		Select(termbase.FieldID).
		Only(ctx)
	if err != nil {
		return false, err
	}
	return client.Term.Query().Where(term.TermBaseIDEQ(base.ID)).Exist(ctx)
}

// WithinWork locks the physical work row first and then reads the projection inside one real
// transaction.
func (r *ProjectRepository) WithinWork(ctx context.Context, id int64, command func(project.WorkWriter) error) error {
	return storageError(postgres.InTx(ctx, r.db, func(tx pgx.Tx) error {
		client := postgres.ORM(tx)
		row, err := client.ProjectSet.Query().Where(projectset.IDEQ(id)).ForUpdate().Only(ctx)
		if err != nil {
			return err
		}
		return command(&workWriter{tx: tx, value: workValue(row)})
	}))
}

// WithinChapter locks the physical project row first and then reads its detail view, attributing the
// edits of this transaction to the editing account.
func (r *ProjectRepository) WithinChapter(ctx context.Context, id int64, actorID int64, command func(project.ChapterWriter) error) error {
	return storageError(postgres.InTx(ctx, r.db, func(tx pgx.Tx) error {
		if err := postgres.BindEditActor(ctx, tx, actorID); err != nil {
			return err
		}
		client := postgres.ORM(tx)
		if _, err := client.Project.Query().Where(entproject.IDEQ(id)).ForUpdate().Only(ctx); err != nil {
			return err
		}
		row, err := client.ProjectDetail.Query().Where(projectdetail.IDEQ(id)).Only(ctx)
		if err != nil {
			return err
		}
		return command(&chapterWriter{tx: tx, value: chapterValue(row)})
	}))
}

// WithinTarget locks the physical target row first and then reads its detail view, attributing the
// edits of this transaction to the editing account.
func (r *ProjectRepository) WithinTarget(ctx context.Context, id int64, actorID int64, command func(project.TargetWriter) error) error {
	return storageError(postgres.InTx(ctx, r.db, func(tx pgx.Tx) error {
		if err := postgres.BindEditActor(ctx, tx, actorID); err != nil {
			return err
		}
		client := postgres.ORM(tx)
		if _, err := client.Target.Query().Where(target.IDEQ(id)).ForUpdate().Only(ctx); err != nil {
			return err
		}
		row, err := client.TargetDetail.Query().Where(targetdetail.IDEQ(id)).Only(ctx)
		if err != nil {
			return err
		}
		return command(&targetWriter{tx: tx, value: targetValue(row)})
	}))
}

// TargetForChapter reads the one target a project owns. The scope is unique, so a second row is a
// real storage fault rather than something to skip.
func (r *ProjectRepository) TargetForChapter(ctx context.Context, projectID int64) (project.Target, error) {
	row, err := postgres.ORM(r.db).TargetDetail.Query().
		Where(targetdetail.ProjectIDEQ(projectID)).
		Only(ctx)
	if err != nil {
		return project.Target{}, storageError(err)
	}
	return targetValue(row), nil
}

// Store rewrites the work metadata and lets the database advance the version. Identity, team and
// creation time are not part of this write.
func (w *workWriter) Store(ctx context.Context, value project.Work) (project.Work, error) {
	row, err := postgres.ORM(w.tx).ProjectSet.UpdateOneID(value.ID).
		SetName(value.Name).
		SetDescription(value.Description).
		SetSourceLanguage(value.SourceLanguage).
		SetTargetLanguage(value.TargetLanguage).
		AddVersion(1).
		Save(ctx)
	if err != nil {
		return project.Work{}, err
	}
	return workValue(row), nil
}

// Store rewrites the chapter metadata and, when asked, replaces its tags in the same transaction.
// The inherited source language and the parent work are never written here.
func (w *chapterWriter) Store(ctx context.Context, value project.Chapter, replaceTags bool) (project.Chapter, error) {
	if err := postgres.ORM(w.tx).Project.UpdateOneID(value.ID).
		SetName(value.Name).
		SetDescription(value.Description).
		SetStatus(value.Status).
		AddVersion(1).
		Exec(ctx); err != nil {
		return project.Chapter{}, err
	}
	if replaceTags {
		if err := replaceProjectTags(ctx, w.tx, value.ID, value.Tags); err != nil {
			return project.Chapter{}, err
		}
	}
	row, err := postgres.ORM(w.tx).ProjectDetail.Query().Where(projectdetail.IDEQ(value.ID)).Only(ctx)
	if err != nil {
		return project.Chapter{}, err
	}
	return chapterValue(row), nil
}

// Store rewrites the target description and lets the database advance the version. The detail view
// is read only, so the physical row is updated and the projection read back.
func (w *targetWriter) Store(ctx context.Context, value project.Target) (project.Target, error) {
	if err := postgres.ORM(w.tx).Target.UpdateOneID(value.ID).
		SetDescription(value.Description).
		AddVersion(1).
		Exec(ctx); err != nil {
		return project.Target{}, err
	}
	row, err := postgres.ORM(w.tx).TargetDetail.Query().Where(targetdetail.IDEQ(value.ID)).Only(ctx)
	if err != nil {
		return project.Target{}, err
	}
	return targetValue(row), nil
}

// replaceProjectTags rewrites the tag rows wholesale. The tags arrive normalized and unique, so the
// insert cannot collide and a collision would mean a real fault.
func replaceProjectTags(ctx context.Context, tx pgx.Tx, id int64, tags []string) error {
	dialectBuilder := entsql.Dialect(dialect.Postgres)
	if _, err := postgres.EntExec(ctx, tx, dialectBuilder.
		Delete(projecttag.Table).
		Where(entsql.EQ(projecttag.FieldProjectID, id))); err != nil {
		return err
	}
	if len(tags) == 0 {
		return nil
	}
	insert := dialectBuilder.Insert(projecttag.Table).
		Columns(projecttag.FieldProjectID, projecttag.FieldTag)
	for _, tag := range tags {
		insert.Values(id, tag)
	}
	_, err := postgres.EntExec(ctx, tx, insert)
	return err
}

// Notify publishes one notification for this chapter.
func (w *chapterWriter) Notify(ctx context.Context, id int64, kind string) error {
	return postgres.Notify(ctx, w.tx, w.value.ID, id, kind)
}

// Notify publishes one notification for the project that owns this target.
func (w *targetWriter) Notify(ctx context.Context, id int64, kind string) error {
	return postgres.Notify(ctx, w.tx, w.value.ProjectID, id, kind)
}
