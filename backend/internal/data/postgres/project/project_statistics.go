package project

import (
	"context"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"

	"poncis/backend/internal/biz/project"
	"poncis/backend/internal/data/postgres"
	"poncis/backend/internal/data/postgres/ent/asset"
	"poncis/backend/internal/data/postgres/ent/currentproof"
	"poncis/backend/internal/data/postgres/ent/currenttranslation"
	"poncis/backend/internal/data/postgres/ent/page"
	entproject "poncis/backend/internal/data/postgres/ent/project"
	"poncis/backend/internal/data/postgres/ent/sourcedetail"
)

// Statistics aggregates a single database snapshot. Sources and drafts belong
// to live pages; retained upload assets are counted once, separately from
// generated exports and incomplete uploads. The current_* views select each
// source's newest saved record before emptiness is tested, so a latest empty
// save stays current and one source is never counted twice. A blank line of a
// text page is a derived separator, not a required original.
func (r *ProjectRepository) Statistics(ctx context.Context, projectID int64) (project.Statistics, error) {
	pageTable := entsql.Table(page.Table)
	pageTable.SetDialect(dialect.Postgres)
	detailTable := entsql.Table(sourcedetail.Table)
	detailTable.SetDialect(dialect.Postgres)
	translationTable := entsql.Table(currenttranslation.Table)
	translationTable.SetDialect(dialect.Postgres)
	proofTable := entsql.Table(currentproof.Table)
	proofTable.SetDialect(dialect.Postgres)
	assetTable := entsql.Table(asset.Table)
	assetTable.SetDialect(dialect.Postgres)
	visiblePages := postgres.EntSelect(page.Table,
		pageTable.C(page.FieldID),
		pageTable.C(page.FieldKind),
	)
	visiblePages.Where(entsql.EQ(pageTable.C(page.FieldProjectID), projectID))
	visiblePages.Where(entsql.In(pageTable.C(page.FieldKind), "image", "text"))
	visibleTable := entsql.Table("visible_pages").As("vp")
	visibleTable.SetDialect(dialect.Postgres)
	pageAssets := postgres.EntSelect(page.Table, pageTable.C(page.FieldID))
	pageAssets.Where(entsql.EQ(pageTable.C(page.FieldProjectID), projectID))
	pageAssets.Where(entsql.ColumnsEQ(pageTable.C(page.FieldAssetID), assetTable.C(asset.FieldID)))
	storedAssets := postgres.EntSelect(asset.Table,
		assetTable.C(asset.FieldID),
		assetTable.C(asset.FieldSizeBytes),
	)
	storedAssets.Where(entsql.EQ(assetTable.C(asset.FieldProjectID), projectID))
	storedAssets.Where(entsql.NEQ(assetTable.C(asset.FieldPurpose), "export"))
	storedAssets.Where(entsql.NotIn(assetTable.C(asset.FieldStatus), "registered", "pending"))
	storedAssets.Where(entsql.Exists(pageAssets))
	currentSources := postgres.EntSelect(sourcedetail.Table,
		detailTable.C(sourcedetail.FieldID),
		detailTable.C(sourcedetail.FieldRaw),
	)
	currentSources.Join(visibleTable).OnP(entsql.ColumnsEQ(
		visibleTable.C(page.FieldID), detailTable.C(sourcedetail.FieldPageID)))
	currentSources.Where(entsql.EQ(detailTable.C(sourcedetail.FieldRequirement), "required"))
	sourceTable := entsql.Table("current_sources").As("cs")
	sourceTable.SetDialect(dialect.Postgres)
	currentTranslations := postgres.EntSelect(currenttranslation.Table,
		translationTable.C(currenttranslation.FieldContent),
		translationTable.C(currenttranslation.FieldSourceID),
	)
	currentTranslations.Join(sourceTable).OnP(entsql.ColumnsEQ(
		sourceTable.C(sourcedetail.FieldID), translationTable.C(currenttranslation.FieldSourceID)))
	currentProofs := postgres.EntSelect(currentproof.Table,
		proofTable.C(currentproof.FieldContent),
		proofTable.C(currentproof.FieldSourceID),
	)
	currentProofs.Join(sourceTable).OnP(entsql.ColumnsEQ(
		sourceTable.C(sourcedetail.FieldID), proofTable.C(currentproof.FieldSourceID)))
	// Scalar aggregates read their CTE through their own table reference; joined
	// references above are aliased inside the CTE and must not leak outward.
	visibleCTE := entsql.Table("visible_pages")
	visibleCTE.SetDialect(dialect.Postgres)
	sourceCTE := entsql.Table("current_sources")
	sourceCTE.SetDialect(dialect.Postgres)
	translationCTE := entsql.Table("current_translations")
	translationCTE.SetDialect(dialect.Postgres)
	proofCTE := entsql.Table("current_proofs")
	proofCTE.SetDialect(dialect.Postgres)
	storedCTE := entsql.Table("stored_assets")
	storedCTE.SetDialect(dialect.Postgres)
	// The whitespace class is a bound value, so the regexp never becomes SQL text.
	whitespace := "[[:space:]\u0085\u00A0\u1680\u2000-\u200A\u2028\u2029\u202F\u205F\u3000]"
	stats := entsql.Dialect(dialect.Postgres).Select()
	pages := entsql.Dialect(dialect.Postgres).Select()
	pages.From(visibleCTE)
	pages.AppendSelectExpr(postgres.Call(postgres.Count))
	stats.AppendSelectExprAs(pages, "page_count")
	sources := entsql.Dialect(dialect.Postgres).Select()
	sources.From(sourceCTE)
	sources.AppendSelectExpr(postgres.Call(postgres.Count))
	stats.AppendSelectExprAs(sources, "source_count")
	translated := entsql.Dialect(dialect.Postgres).Select()
	translated.From(translationCTE)
	translated.AppendSelectExpr(postgres.Filter(
		postgres.Call(postgres.Count),
		postgres.Compare(postgres.Column(translationCTE.C(currenttranslation.FieldContent)), entsql.OpNEQ, ""),
	))
	stats.AppendSelectExprAs(translated, "translated_count")
	proofread := entsql.Dialect(dialect.Postgres).Select()
	proofread.From(proofCTE)
	proofread.AppendSelectExpr(postgres.Filter(
		postgres.Call(postgres.Count),
		postgres.Compare(postgres.Column(proofCTE.C(currentproof.FieldContent)), entsql.OpNEQ, ""),
	))
	stats.AppendSelectExprAs(proofread, "proofread_count")
	sourceCharacters := entsql.Dialect(dialect.Postgres).Select()
	sourceCharacters.From(sourceCTE)
	sourceCharacters.AppendSelectExpr(postgres.Call(postgres.Coalesce,
		postgres.Call(postgres.Sum, postgres.Call(postgres.TextLength, postgres.Call(
			postgres.RegexpReplace, postgres.Column(sourceCTE.C(sourcedetail.FieldRaw)), whitespace, "", "g"))),
		int64(0),
	))
	stats.AppendSelectExprAs(sourceCharacters, "source_characters")
	translationCharacters := entsql.Dialect(dialect.Postgres).Select()
	translationCharacters.From(translationCTE)
	translationCharacters.AppendSelectExpr(postgres.Call(postgres.Coalesce,
		postgres.Call(postgres.Sum, postgres.Call(postgres.TextLength, postgres.Call(
			postgres.RegexpReplace, postgres.Column(translationCTE.C(currenttranslation.FieldContent)), whitespace, "", "g"))),
		int64(0),
	))
	stats.AppendSelectExprAs(translationCharacters, "translation_characters")
	stored := entsql.Dialect(dialect.Postgres).Select()
	stored.From(storedCTE)
	stored.AppendSelectExpr(postgres.BigInt(postgres.Call(postgres.Coalesce,
		postgres.Call(postgres.Sum, postgres.Column(storedCTE.C(asset.FieldSizeBytes))),
		int64(0),
	)))
	stats.AppendSelectExprAs(stored, "storage_bytes")
	unmeasured := entsql.Dialect(dialect.Postgres).Select()
	unmeasured.From(storedCTE)
	unmeasured.AppendSelectExpr(postgres.Filter(
		postgres.Call(postgres.Count),
		entsql.IsNull(storedCTE.C(asset.FieldSizeBytes)),
	))
	stats.AppendSelectExprAs(unmeasured, "unmeasured_assets")
	with := entsql.With("visible_pages")
	with.As(visiblePages)
	with.With("current_sources").As(currentSources)
	with.With("current_translations").As(currentTranslations)
	with.With("current_proofs").As(currentProofs)
	with.With("stored_assets").As(storedAssets)
	// The real chapter row keeps the one-row result for an existing project and
	// yields no row (not an empty success) for an unknown one.
	projectTable := entsql.Table(entproject.Table).As("p")
	projectTable.SetDialect(dialect.Postgres)
	stats.From(projectTable)
	stats.Where(entsql.EQ(projectTable.C(entproject.FieldID), projectID))
	stats.Prefix(with)
	value, err := postgres.EntOne[project.Statistics](ctx, r.db, stats)
	return value, postgres.StorageError(err)
}
