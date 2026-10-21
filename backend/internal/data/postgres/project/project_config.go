package project

import (
	"context"

	"github.com/jackc/pgx/v5"

	"poncis/backend/internal/biz/project"
	"poncis/backend/internal/data/postgres"
	entproject "poncis/backend/internal/data/postgres/ent/project"
	"poncis/backend/internal/data/postgres/ent/projectdetail"
	"poncis/backend/internal/data/postgres/ent/projectset"
	"poncis/backend/internal/data/postgres/ent/term"
	"poncis/backend/internal/data/postgres/ent/termbase"
)

type workWriter struct {
	tx    pgx.Tx
	value project.Work
}
type chapterWriter struct {
	tx      pgx.Tx
	value   project.Chapter
	actorID int64
}

var _ project.ConfigRepository = (*ProjectRepository)(nil)
var _ project.WorkWriter = (*workWriter)(nil)
var _ project.ChapterWriter = (*chapterWriter)(nil)

func (w *workWriter) Work() project.Work          { return w.value }
func (w *chapterWriter) Chapter() project.Chapter { return w.value }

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
	return postgres.StorageError(postgres.InTx(ctx, r.db, func(tx pgx.Tx) error {
		client := postgres.ORM(tx)
		row, err := client.ProjectSet.Query().Where(projectset.IDEQ(id)).ForUpdate().Only(ctx)
		if err != nil {
			return err
		}
		return command(&workWriter{tx: tx, value: workValue(row)})
	}))
}

// WithinChapter locks the physical project row first and then reads its detail view, handing the
// editing account to the chapter command so each edit credits that account explicitly.
func (r *ProjectRepository) WithinChapter(ctx context.Context, id int64, actorID int64, command func(project.ChapterWriter) error) error {
	return postgres.StorageError(postgres.InTx(ctx, r.db, func(tx pgx.Tx) error {
		client := postgres.ORM(tx)
		if _, err := client.Project.Query().Where(entproject.IDEQ(id)).ForUpdate().Only(ctx); err != nil {
			return err
		}
		row, err := client.ProjectDetail.Query().Where(projectdetail.IDEQ(id)).Only(ctx)
		if err != nil {
			return err
		}
		return command(&chapterWriter{tx: tx, value: chapterValue(row), actorID: actorID})
	}))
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

// Store rewrites the chapter metadata. The inherited source language and the parent work are never
// written here.
func (w *chapterWriter) Store(ctx context.Context, value project.Chapter) (project.Chapter, error) {
	if err := postgres.ORM(w.tx).Project.UpdateOneID(value.ID).
		SetName(value.Name).
		SetDescription(value.Description).
		SetStatus(value.Status).
		AddVersion(1).
		Exec(ctx); err != nil {
		return project.Chapter{}, err
	}
	row, err := postgres.ORM(w.tx).ProjectDetail.Query().Where(projectdetail.IDEQ(value.ID)).Only(ctx)
	if err != nil {
		return project.Chapter{}, err
	}
	return chapterValue(row), nil
}

// Notify publishes one notification for this chapter and credits the editing account with the edit.
func (w *chapterWriter) Notify(ctx context.Context, id int64, kind string) error {
	return postgres.NotifyEdit(ctx, w.tx, w.actorID, w.value.ID, id, kind)
}
