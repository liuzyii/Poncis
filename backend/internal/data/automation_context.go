package data

import (
	"context"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/automation"
	"poncis/backend/internal/biz/editing"
	"poncis/backend/internal/data/ent/currentterm"
	"poncis/backend/internal/data/ent/currenttranslation"
	"poncis/backend/internal/data/ent/page"
	"poncis/backend/internal/data/ent/projectdetail"
	"poncis/backend/internal/data/ent/sourcedetail"
	"poncis/backend/internal/data/ent/termbasedetail"
	"poncis/backend/internal/data/postgres"
)

// LanguagePair locks the real chapter and reports the language pair its project set defines.
func (w *automationWriter) LanguagePair(ctx context.Context, projectID int64) (automation.LanguagePair, error) {
	if err := w.requireWritableProject(ctx, projectID); err != nil {
		return automation.LanguagePair{}, err
	}
	chapter, err := postgres.ORM(w.tx).ProjectDetail.Query().
		Where(projectdetail.IDEQ(projectID)).
		Select(projectdetail.FieldProjectSetID, projectdetail.FieldSourceLanguage, projectdetail.FieldTargetLanguage).
		ForShare().
		Only(ctx)
	if err != nil {
		return automation.LanguagePair{}, err
	}
	return automation.LanguagePair{
		ProjectID:    projectID,
		ProjectSetID: chapter.ProjectSetID,
		Source:       chapter.SourceLanguage,
		Target:       chapter.TargetLanguage,
	}, nil
}

// Pages orders readable pages globally like the overview. One extra row detects an oversized
// batch instead of silently discarding its tail.
func (w *automationWriter) Pages(ctx context.Context, projectID int64, scope *int64) ([]editing.Page, error) {
	query := postgres.ORM(w.tx).Page.Query().
		Where(page.ProjectIDEQ(projectID), page.KindIn("image", "text")).
		Order(page.ByOrderKey(), page.ByID()).
		Limit(5001)
	if scope != nil {
		query = query.Where(page.IDEQ(*scope))
	}
	rows, err := query.All(ctx)
	if err != nil {
		return nil, err
	}
	if len(rows) > 5000 {
		return nil, &biz.Error{Code: biz.CodeInvalid, Message: "Project has more than 5000 pages"}
	}
	values := make([]editing.Page, 0, len(rows))
	for _, row := range rows {
		values = append(values, pageValue(row))
	}
	return values, nil
}

// LiveSources lists every live line of one page; callers filter the derived requirement
// themselves, because the same list decides whether a page is an initial page before any filtering.
func (w *automationWriter) LiveSources(ctx context.Context, pageID int64) ([]editing.Source, error) {
	return readPageSources(ctx, w.tx, pageID)
}

// CaptureContext freezes the chapter prose, the current and adjacent pages, and the thin
// terminology snapshot. Every statement reads at the transaction's own isolation, which the
// caller keeps open around them; the budgets stay in the business layer.
func (w *automationWriter) CaptureContext(ctx context.Context, projectID int64, fileID int64) (automation.TranslationContext, []automation.TermReference, error) {
	value := automation.TranslationContext{Version: 1, AdjacentPages: []automation.PageContext{}}
	client := postgres.ORM(w.tx)
	chapter, err := client.ProjectDetail.Query().
		Where(projectdetail.IDEQ(projectID)).
		Select(
			projectdetail.FieldName, projectdetail.FieldDescription, projectdetail.FieldProjectSetID,
		).
		ForShare().
		Only(ctx)
	if err != nil {
		return automation.TranslationContext{}, nil, err
	}
	value.Project.Name = chapter.Name
	value.Project.Description = chapter.Description
	// Narrative order follows the overview's pages, read together at one snapshot. The window
	// numbers the whole chapter, the current page fixes the window, and a per-page line window
	// caps each slice before any row leaves the database.
	pageTable := entsql.Table(page.Table)
	pageTable.SetDialect(dialect.Postgres)
	detailTable := entsql.Table(sourcedetail.Table)
	detailTable.SetDialect(dialect.Postgres)
	translationTable := entsql.Table(currenttranslation.Table).As("ct")
	translationTable.SetDialect(dialect.Postgres)
	rankedPages := postgres.EntSelect(page.Table)
	rankedPages.Where(entsql.EQ(pageTable.C(page.FieldProjectID), projectID))
	rankedPages.Where(entsql.In(pageTable.C(page.FieldKind), "image", "text"))
	rankedPages.AppendSelectExprAs(
		entsql.RowNumber().OrderBy(pageTable.C(page.FieldOrderKey), pageTable.C(page.FieldID)),
		"seq",
	)
	rankedTable := entsql.Table("ranked_pages")
	rankedTable.SetDialect(dialect.Postgres)
	currentSeq := postgres.EntSelect("ranked_pages", rankedTable.C("seq"))
	currentSeq.Where(entsql.EQ(rankedTable.C(page.FieldID), fileID))
	currentPageTable := entsql.Table("current_page")
	currentPageTable.SetDialect(dialect.Postgres)
	currentValue := postgres.EntSelect("current_page", currentPageTable.C("seq"))
	nearby := postgres.EntSelect("ranked_pages")
	nearby.AppendSelectExprAs(postgres.Case(
		postgres.Compare(postgres.Column(rankedTable.C(page.FieldID)), entsql.OpEQ, fileID),
		"current",
		postgres.Case(
			postgres.Compare(postgres.Column(rankedTable.C("seq")), entsql.OpLT, postgres.Scalar(currentValue)),
			"previous",
			"next",
		),
	), "relation")
	nearby.Where(postgres.Compare(
		postgres.Call(postgres.Absolute, postgres.Arithmetic(
			postgres.Column(rankedTable.C("seq")), entsql.OpSub, postgres.Scalar(currentValue))),
		entsql.OpLTE, 1,
	))
	nearbyIDs := postgres.EntSelect("nearby", entsql.Table("nearby").C(page.FieldID))
	lines := postgres.EntSelect(sourcedetail.Table,
		detailTable.C(sourcedetail.FieldPageID),
		detailTable.C(sourcedetail.FieldID),
		detailTable.C(sourcedetail.FieldOrder),
		detailTable.C(sourcedetail.FieldRaw),
		detailTable.C(sourcedetail.FieldX),
		detailTable.C(sourcedetail.FieldY),
		detailTable.C(sourcedetail.FieldPositionType),
		detailTable.C(sourcedetail.FieldRequirement),
	)
	lines.LeftJoin(translationTable).OnP(entsql.ColumnsEQ(
		translationTable.C(currenttranslation.FieldSourceID), detailTable.C(sourcedetail.FieldID)))
	lines.Where(entsql.In(detailTable.C(sourcedetail.FieldPageID), nearbyIDs))
	lines.AppendSelectAs(translationTable.C(currenttranslation.FieldContent), "translation")
	lines.AppendSelectExprAs(entsql.RowNumber().
		PartitionBy(detailTable.C(sourcedetail.FieldPageID)).
		OrderBy(detailTable.C(sourcedetail.FieldOrder), detailTable.C(sourcedetail.FieldID)),
		"line_no")
	nearbyTable := entsql.Table("nearby").As("n")
	nearbyTable.SetDialect(dialect.Postgres)
	lineTable := entsql.Table("l")
	lineTable.SetDialect(dialect.Postgres)
	query := entsql.Dialect(dialect.Postgres).Select()
	query.From(nearbyTable)
	// The per-page cap is compared directly with the bigint line number so the
	// parameter types are fixed by the column, not guessed from a CASE result.
	query.LeftJoin(lines.As("l")).OnP(entsql.And(
		entsql.ColumnsEQ(lineTable.C(sourcedetail.FieldPageID), nearbyTable.C(page.FieldID)),
		entsql.Or(
			entsql.And(
				entsql.EQ(nearbyTable.C(page.FieldID), fileID),
				postgres.Compare(postgres.Column(lineTable.C("line_no")), entsql.OpLTE, int64(3001)),
			),
			entsql.And(
				entsql.NEQ(nearbyTable.C(page.FieldID), fileID),
				postgres.Compare(postgres.Column(lineTable.C("line_no")), entsql.OpLTE, int64(201)),
			),
		),
	))
	query.AppendSelectAs(nearbyTable.C(page.FieldID), "page_id")
	query.AppendSelectAs(nearbyTable.C(page.FieldName), "path")
	query.AppendSelectAs(nearbyTable.C("relation"), "relation")
	query.AppendSelectAs(lineTable.C(sourcedetail.FieldID), "source_id")
	query.AppendSelectAs(lineTable.C(sourcedetail.FieldRaw), "content")
	query.AppendSelectAs(lineTable.C("translation"), "translation")
	query.AppendSelectAs(lineTable.C(sourcedetail.FieldX), "x")
	query.AppendSelectAs(lineTable.C(sourcedetail.FieldY), "y")
	query.AppendSelectAs(lineTable.C(sourcedetail.FieldPositionType), "position_type")
	query.AppendSelectAs(lineTable.C(sourcedetail.FieldRequirement), "requirement")
	query.OrderBy(
		nearbyTable.C("seq"),
		lineTable.C(sourcedetail.FieldOrder),
		lineTable.C(sourcedetail.FieldID),
	)
	with := entsql.With("ranked_pages")
	with.As(rankedPages)
	with.With("current_page").As(currentSeq)
	with.With("nearby").As(nearby)
	query.Prefix(with)
	rows, err := postgres.EntMany[struct {
		PageID      int64    `db:"page_id"`
		Path        string   `db:"path"`
		Relation    string   `db:"relation"`
		SourceID    *int64   `db:"source_id"`
		Content     *string  `db:"content"`
		Translation *string  `db:"translation"`
		X           *float64 `db:"x"`
		Y           *float64 `db:"y"`
		Position    *string  `db:"position_type"`
		Requirement *string  `db:"requirement"`
	}](ctx, w.tx, query)
	if err != nil {
		return automation.TranslationContext{}, nil, err
	}
	truncate := func(text string, limit int) (string, bool) {
		runes := []rune(text)
		if len(runes) <= limit {
			return text, false
		}
		return string(runes[:limit]), true
	}
	pages := []automation.PageContext{}
	for _, row := range rows {
		if len(pages) == 0 || pages[len(pages)-1].PageID != row.PageID {
			pages = append(pages, automation.PageContext{
				PageID: row.PageID, Path: row.Path, Relation: row.Relation,
				Sources: []automation.ContextLine{},
			})
		}
		if row.SourceID == nil {
			continue
		}
		page := &pages[len(pages)-1]
		line := automation.ContextLine{
			SourceID:     *row.SourceID,
			Content:      *row.Content,
			Translation:  "",
			X:            row.X,
			Y:            row.Y,
			PositionType: row.Position,
		}
		if row.Requirement != nil {
			line.Requirement = *row.Requirement
		}
		if row.Translation != nil {
			line.Translation = *row.Translation
		}
		content, contentCut := truncate(line.Content, 2048)
		translation, translationCut := truncate(line.Translation, 4096)
		line.Content, line.Translation = content, translation
		line.Truncated = contentCut || translationCut
		page.Sources = append(page.Sources, line)
	}
	for _, page := range pages {
		if page.Relation == "current" {
			value.CurrentPage = page
			continue
		}
		value.AdjacentPages = append(value.AdjacentPages, page)
	}
	// The glossary is a thin projection of the work's own bank.
	base, err := client.TermBaseDetail.Query().
		Where(termbasedetail.ProjectSetIDEQ(chapter.ProjectSetID)).
		Select(termbasedetail.FieldID).
		Only(ctx)
	if err != nil {
		return automation.TranslationContext{}, nil, err
	}
	terms, err := client.CurrentTerm.Query().
		Where(currentterm.TermBaseIDEQ(base.ID)).
		Order(currentterm.BySource()).
		All(ctx)
	if err != nil {
		return automation.TranslationContext{}, nil, err
	}
	references := make([]automation.TermReference, 0, len(terms))
	for _, row := range terms {
		references = append(references, automation.TermReference{Source: row.Source, Target: row.Target, Tip: row.Tip, Type: row.Type})
	}
	return value, references, nil
}

// SourceLanguage captures the work's own configured original language for page analysis.
func (w *automationWriter) SourceLanguage(ctx context.Context, projectID int64) (string, error) {
	if err := w.requireWritableProject(ctx, projectID); err != nil {
		return "", err
	}
	row, err := postgres.ORM(w.tx).ProjectDetail.Query().
		Where(projectdetail.IDEQ(projectID)).
		Select(projectdetail.FieldSourceLanguage).
		ForShare().
		Only(ctx)
	if err != nil {
		return "", err
	}
	return row.SourceLanguage, nil
}

func (w *automationWriter) requireWritableProject(ctx context.Context, projectID int64) error {
	archived, err := w.lockProject(ctx, projectID)
	if err != nil {
		return err
	}
	if archived {
		return &biz.Error{Code: biz.CodeConflict, Message: "Project is archived"}
	}
	return nil
}
