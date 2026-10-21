package automation

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/automation"
	"poncis/backend/internal/biz/terminology"
	"poncis/backend/internal/data/postgres"
	editingdata "poncis/backend/internal/data/postgres/editing"
	entmodel "poncis/backend/internal/data/postgres/ent"
	"poncis/backend/internal/data/postgres/ent/currentterm"
	"poncis/backend/internal/data/postgres/ent/currenttranslation"
	"poncis/backend/internal/data/postgres/ent/projectdetail"
	"poncis/backend/internal/data/postgres/ent/sourcedetail"
	"poncis/backend/internal/data/postgres/ent/termbasedetail"
	terminologydata "poncis/backend/internal/data/postgres/terminology"
)

type termReviewWriter struct {
	*editingdata.PageLocks
	tx      pgx.Tx
	actorID int64
}

var _ automation.ExtractionWriter = (*termReviewWriter)(nil)

// Terms binds a terminology writer to this very transaction and to the work's own bank.
func (w *termReviewWriter) Terms(ctx context.Context, baseID int64) (terminology.Writer, error) {
	return terminologydata.NewWriter(ctx, w.tx, baseID, w.actorID)
}

// ExtractionBase verifies that the chapter belongs to a writable project and returns the one
// shared bank of its work. The caller's transaction keeps the chapter stable while it compares
// the bank identifier; the bank itself is locked later by the terminology writer.
func (w *termReviewWriter) ExtractionBase(ctx context.Context, projectID int64) (terminology.Base, error) {
	if err := w.RequireWritableProject(ctx, projectID); err != nil {
		return terminology.Base{}, err
	}
	chapter, err := postgres.ORM(w.tx).ProjectDetail.Query().
		Where(projectdetail.IDEQ(projectID)).
		Select(projectdetail.FieldProjectSetID).
		ForShare().
		Only(ctx)
	if err != nil {
		return terminology.Base{}, err
	}
	base, err := postgres.ORM(w.tx).TermBaseDetail.Query().
		Where(termbasedetail.ProjectSetIDEQ(chapter.ProjectSetID)).
		Only(ctx)
	if err != nil {
		return terminology.Base{}, err
	}
	return terminologydata.BaseValue(base), nil
}

// TermInput covers saved originals, independent current translations and proofs, plus the shared bank.
// The caller reads it inside a short admission or claim transaction; no page or source row is
// held while inference runs.
func (w *automationWriter) TermInput(ctx context.Context, projectID int64) (automation.TermExtractionInput, error) {
	client := postgres.ORM(w.tx)
	in := automation.TermExtractionInput{ProjectID: projectID, Pairs: []automation.TermPair{}, Existing: automation.TermBankSnapshot{Terms: []automation.TermReference{}}}
	archived, err := w.LockProject(ctx, projectID)
	if err != nil {
		return automation.TermExtractionInput{}, err
	}
	if archived {
		return automation.TermExtractionInput{}, &biz.Error{Code: biz.CodeConflict, Message: "Project is archived"}
	}
	// The visible pages use the same canonical order as the project overview.
	pages, err := w.Pages(ctx, projectID, nil)
	if err != nil {
		return automation.TermExtractionInput{}, err
	}
	visible := make([]int64, 0, len(pages))
	pageOrder := make(map[int64]int, len(pages))
	for index, page := range pages {
		pageOrder[page.ID] = index
		visible = append(visible, page.ID)
	}
	sourceQuery := client.SourceDetail.Query().Where(sourcedetail.ProjectIDEQ(projectID), sourcedetail.PageIDIn(visible...), sourcedetail.RequirementEQ("required")).Order(sourcedetail.ByID())
	sources, err := sourceQuery.All(ctx)
	if err != nil {
		return automation.TermExtractionInput{}, err
	}
	ids := make([]int64, 0, len(sources))
	for _, row := range sources {
		ids = append(ids, row.ID)
	}
	// Narrative order follows the visible pages and the source order inside each page.
	slices.SortFunc(sources, func(a, b *entmodel.SourceDetail) int {
		if order := cmp.Compare(pageOrder[a.PageID], pageOrder[b.PageID]); order != 0 {
			return order
		}
		if order := cmp.Compare(a.Order, b.Order); order != 0 {
			return order
		}
		return cmp.Compare(a.ID, b.ID)
	})
	// The current view already selects the newest saved text of each source; an empty latest
	// record is still that source's current value and is judged below, never by old rows.
	rows, err := client.CurrentTranslation.Query().
		Where(currenttranslation.ProjectIDEQ(projectID), currenttranslation.SourceIDIn(ids...)).
		All(ctx)
	if err != nil {
		return automation.TermExtractionInput{}, err
	}
	byTranslation := make(map[int64]*entmodel.CurrentTranslation, len(rows))
	for _, row := range rows {
		byTranslation[row.SourceID] = row
	}
	byProof, err := editingdata.CurrentProofs(ctx, w.tx, ids)
	if err != nil {
		return automation.TermExtractionInput{}, err
	}
	for _, original := range sources {
		if strings.TrimSpace(original.Raw) == "" {
			continue
		}
		pair := automation.TermPair{Source: original.Raw}
		if current := byTranslation[original.ID]; current != nil && strings.TrimSpace(current.Content) != "" {
			pair.Target = current.Content
		}
		if current, found := byProof[original.ID]; found {
			pair.Proof = current.Content
		}
		in.Pairs = append(in.Pairs, pair)
	}
	chapter, err := client.ProjectDetail.Query().
		Where(projectdetail.IDEQ(projectID)).
		Select(projectdetail.FieldProjectSetID).
		Only(ctx)
	if err != nil {
		return automation.TermExtractionInput{}, err
	}
	base, err := client.TermBaseDetail.Query().
		Where(termbasedetail.ProjectSetIDEQ(chapter.ProjectSetID)).
		Only(ctx)
	if err != nil {
		return automation.TermExtractionInput{}, err
	}
	value := terminologydata.BaseValue(base)
	in.Existing.BaseID = value.ID
	terms, err := client.CurrentTerm.Query().Where(currentterm.TermBaseIDEQ(value.ID)).Order(currentterm.BySource()).All(ctx)
	if err != nil {
		return automation.TermExtractionInput{}, err
	}
	for _, row := range terms {
		in.Existing.Terms = append(in.Existing.Terms, automation.TermReference{Source: row.Source, Target: row.Target, Tip: row.Tip, Type: row.Type})
	}
	return in, nil
}
