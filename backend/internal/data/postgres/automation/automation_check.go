package automation

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"poncis/backend/internal/biz/automation"
	"poncis/backend/internal/biz/editing"
	"poncis/backend/internal/data/postgres"
	editingdata "poncis/backend/internal/data/postgres/editing"
	"poncis/backend/internal/data/postgres/ent/currentproof"
	"poncis/backend/internal/data/postgres/ent/currentterm"
	"poncis/backend/internal/data/postgres/ent/currenttranslation"
	"poncis/backend/internal/data/postgres/ent/page"
	"poncis/backend/internal/data/postgres/ent/projectdetail"
	"poncis/backend/internal/data/postgres/ent/sourcedetail"
	"poncis/backend/internal/data/postgres/ent/termbase"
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
	err := pgx.BeginTxFunc(ctx, r.db, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		client := postgres.ORM(tx)
		page, err := client.Page.Query().Where(page.IDEQ(in.PageID)).Only(ctx)
		if err != nil {
			return err
		}
		chapter, err := client.ProjectDetail.Query().Where(projectdetail.IDEQ(page.ProjectID)).Only(ctx)
		if err != nil {
			return err
		}
		out.Page = editing.PageState{Page: editingdata.PageValue(page), ProjectArchived: chapter.Status == "archived"}
		out.LanguagePair = automation.LanguagePair{ProjectID: page.ProjectID, ProjectSetID: chapter.ProjectSetID, Source: chapter.SourceLanguage, Target: chapter.TargetLanguage}
		originals, err := client.SourceDetail.Query().Where(sourcedetail.PageIDEQ(page.ID), sourcedetail.RequirementEQ("required")).Order(sourcedetail.ByOrder(), sourcedetail.ByID()).All(ctx)
		if err != nil {
			return err
		}
		ids := make([]int64, len(originals))
		bySource := make(map[int64]int, len(originals))
		out.Lines = make([]automation.CheckSource, len(originals))
		for i, row := range originals {
			ids[i], bySource[row.ID] = row.ID, i
			out.Lines[i] = automation.CheckSource{SourceID: row.ID, Source: row.Raw}
		}
		if len(ids) > 0 {
			// One current row per source: the view takes the newest saved text first, so an empty
			// latest record is reported as empty rather than replaced by an older nonempty one.
			current, err := client.CurrentTranslation.Query().
				Where(currenttranslation.ProjectIDEQ(page.ProjectID), currenttranslation.SourceIDIn(ids...)).
				All(ctx)
			if err != nil {
				return err
			}
			for _, row := range current {
				line := &out.Lines[bySource[row.SourceID]]
				line.TranslationID, line.Target = row.ID, row.Content
			}
			proofs, err := client.CurrentProof.Query().
				Where(currentproof.ProjectIDEQ(page.ProjectID), currentproof.SourceIDIn(ids...)).All(ctx)
			if err != nil {
				return err
			}
			for _, row := range proofs {
				line := &out.Lines[bySource[row.SourceID]]
				line.ProofID, line.Proof = row.ID, row.Content
			}
		}
		base, err := client.TermBase.Query().Where(termbase.ProjectSetIDEQ(chapter.ProjectSetID)).Only(ctx)
		if err != nil {
			return err
		}
		out.TermBaseID, out.TermBaseVersion = base.ID, base.Version
		terms, err := client.CurrentTerm.Query().Where(currentterm.TermBaseIDEQ(base.ID)).Order(currentterm.BySource(), currentterm.ByID()).All(ctx)
		if err != nil {
			return err
		}
		out.Terms = make([]automation.TermReference, len(terms))
		for i, row := range terms {
			out.Terms[i] = automation.TermReference{Source: row.Source, Target: row.Target, Tip: row.Tip, Type: row.Type}
		}
		return nil
	})
	return out, postgres.StorageError(err)
}
