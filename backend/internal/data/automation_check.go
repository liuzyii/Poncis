package data

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"poncis/backend/internal/biz/automation"
	"poncis/backend/internal/biz/editing"
	"poncis/backend/internal/data/ent/file"
	"poncis/backend/internal/data/ent/fileversion"
	"poncis/backend/internal/data/ent/projectdetail"
	"poncis/backend/internal/data/ent/source"
	"poncis/backend/internal/data/ent/targetdetail"
	"poncis/backend/internal/data/ent/term"
	"poncis/backend/internal/data/ent/termbase"
	"poncis/backend/internal/data/ent/translation"
	"poncis/backend/internal/data/postgres"
)

type CheckRepository struct{ db *pgxpool.Pool }

func NewCheckRepository(db *pgxpool.Pool) (*CheckRepository, error) {
	if db == nil {
		return nil, errors.New("text checks require a database pool")
	}
	return &CheckRepository{db: db}, nil
}

// CheckSnapshot takes one consistent, read-only snapshot. No row locks or connection survive into
// inference, and the workflow has no writer through which it could change the text it inspects.
func (r *CheckRepository) CheckSnapshot(ctx context.Context, in automation.CheckRequest) (automation.CheckSnapshot, error) {
	var out automation.CheckSnapshot
	err := postgres.InTx(ctx, r.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SET TRANSACTION ISOLATION LEVEL REPEATABLE READ READ ONLY"); err != nil {
			return err
		}
		client := postgres.ORM(tx)
		page, err := client.File.Query().Where(file.IDEQ(in.FileID)).Only(ctx)
		if err != nil {
			return err
		}
		version, err := client.FileVersion.Query().Where(fileversion.IDEQ(in.FileVersionID), fileversion.FileIDEQ(page.ID)).Only(ctx)
		if err != nil {
			return err
		}
		chapter, err := client.ProjectDetail.Query().Where(projectdetail.IDEQ(page.ProjectID)).Only(ctx)
		if err != nil {
			return err
		}
		target, err := client.TargetDetail.Query().Where(targetdetail.IDEQ(in.TargetID), targetdetail.ProjectIDEQ(page.ProjectID)).Only(ctx)
		if err != nil {
			return err
		}
		hidden, err := ancestorsArchived(ctx, tx, page.ID)
		if err != nil {
			return err
		}
		out.Page = editing.PageState{FileState: editing.FileState{File: fileValue(page), AncestorsArchived: hidden || chapter.Status == "archived"}, Version: versionValue(version)}
		out.LanguagePair = automation.LanguagePair{ProjectID: page.ProjectID, ProjectSetID: chapter.ProjectSetID, Source: chapter.SourceLanguage, Target: target.LanguageCode}
		originals, err := client.Source.Query().Where(source.FileVersionIDEQ(version.ID), source.ArchivedEQ(false), source.RequirementEQ("required")).Order(source.ByOrderKey(), source.ByID()).All(ctx)
		if err != nil {
			return err
		}
		ids := make([]int64, len(originals))
		bySource := make(map[int64]int, len(originals))
		out.Lines = make([]automation.CheckLine, len(originals))
		for i, row := range originals {
			ids[i], bySource[row.ID] = row.ID, i
			out.Lines[i] = automation.CheckLine{SourceID: row.ID, SourceTextVersion: row.TextVersion, Source: row.Content}
		}
		if len(ids) > 0 {
			current, err := client.Translation.Query().Where(translation.SourceIDIn(ids...), translation.TargetIDEQ(target.ID)).All(ctx)
			if err != nil {
				return err
			}
			for _, row := range current {
				line := &out.Lines[bySource[row.SourceID]]
				line.TranslationID, line.TranslationVersion = row.ID, row.Version
				line.TranslationSourceTextVersion, line.Target = row.SourceTextVersion, row.Content
			}
		}
		base, err := client.TermBase.Query().Where(termbase.ProjectSetIDEQ(chapter.ProjectSetID)).Only(ctx)
		if err != nil {
			return err
		}
		out.TermBaseID, out.TermBaseVersion = base.ID, base.Version
		terms, err := client.Term.Query().Where(term.TermBaseIDEQ(base.ID)).Order(term.BySource(), term.ByID()).All(ctx)
		if err != nil {
			return err
		}
		out.Terms = make([]automation.TermReference, len(terms))
		for i, row := range terms {
			out.Terms[i] = automation.TermReference{ID: row.ID, Source: row.Source, Target: row.Target, Tip: row.Tip, Version: row.Version}
		}
		return nil
	})
	return out, storageError(err)
}
