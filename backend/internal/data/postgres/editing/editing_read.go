package editing

import (
	"context"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/jackc/pgx/v5"

	"poncis/backend/internal/biz/editing"
	"poncis/backend/internal/data/postgres"
	entmodel "poncis/backend/internal/data/postgres/ent"
	"poncis/backend/internal/data/postgres/ent/currentproof"
	"poncis/backend/internal/data/postgres/ent/currenttranslation"
	"poncis/backend/internal/data/postgres/ent/page"
	"poncis/backend/internal/data/postgres/ent/proof"
	"poncis/backend/internal/data/postgres/ent/source"
	"poncis/backend/internal/data/postgres/ent/sourcedetail"
	"poncis/backend/internal/data/postgres/ent/translation"
)

// translationValue projects one current row. The view itself selects the newest saved record first,
// so empty content is still the current value; stored milliseconds become times only here.
func translationValue(row *entmodel.CurrentTranslation) editing.Translation {
	return editing.Translation{
		ID:          row.ID,
		ProjectID:   row.ProjectID,
		SourceID:    row.SourceID,
		Content:     row.Content,
		CreatedBy:   row.CreatedBy,
		CreatorName: row.CreatorName,
		CreatedAt:   postgres.TimePointer(row.CreatedAt),
	}
}

func proofValue(row *entmodel.CurrentProof) editing.Proof {
	return editing.Proof{
		ID:          row.ID,
		ProjectID:   row.ProjectID,
		SourceID:    row.SourceID,
		Content:     row.Content,
		CreatedBy:   row.CreatedBy,
		CreatorName: row.CreatorName,
		CreatedAt:   postgres.TimePointer(row.CreatedAt),
	}
}

func currentTranslation(ctx context.Context, db postgres.DBTX, sourceID int64) (editing.Translation, error) {
	row, err := postgres.ORM(db).CurrentTranslation.Query().
		Where(currenttranslation.SourceIDEQ(sourceID)).
		Only(ctx)
	if err != nil {
		return editing.Translation{}, err
	}
	return translationValue(row), nil
}

func currentProof(ctx context.Context, db postgres.DBTX, sourceID int64) (editing.Proof, error) {
	row, err := postgres.ORM(db).CurrentProof.Query().
		Where(currentproof.SourceIDEQ(sourceID)).
		Only(ctx)
	if err != nil {
		return editing.Proof{}, err
	}
	return proofValue(row), nil
}

// currentTranslations loads the newest saved text of many sources in one query, which keeps page
// detail assembly free of per-entry reads.
func currentTranslations(ctx context.Context, db postgres.DBTX, sourceIDs []int64) (map[int64]editing.Translation, error) {
	rows, err := postgres.ORM(db).CurrentTranslation.Query().
		Where(currenttranslation.SourceIDIn(sourceIDs...)).
		All(ctx)
	if err != nil {
		return nil, err
	}
	values := make(map[int64]editing.Translation, len(rows))
	for _, row := range rows {
		values[row.SourceID] = translationValue(row)
	}
	return values, nil
}

func CurrentProofs(ctx context.Context, db postgres.DBTX, sourceIDs []int64) (map[int64]editing.Proof, error) {
	rows, err := postgres.ORM(db).CurrentProof.Query().
		Where(currentproof.SourceIDIn(sourceIDs...)).
		All(ctx)
	if err != nil {
		return nil, err
	}
	values := make(map[int64]editing.Proof, len(rows))
	for _, row := range rows {
		values[row.SourceID] = proofValue(row)
	}
	return values, nil
}

// attachCurrentTexts mounts the newest saved translation and proofreading text of every line. Two
// batched queries cover the whole page; no entry is read separately.
func attachCurrentTexts(ctx context.Context, db postgres.DBTX, values []editing.Source) error {
	if len(values) == 0 {
		return nil
	}
	ids := make([]int64, len(values))
	for i := range values {
		ids[i] = values[i].ID
	}
	translations, err := currentTranslations(ctx, db, ids)
	if err != nil {
		return err
	}
	proofs, err := CurrentProofs(ctx, db, ids)
	if err != nil {
		return err
	}
	for i := range values {
		if translation, found := translations[values[i].ID]; found {
			current := translation
			values[i].Translation = &current
		}
		if proof, found := proofs[values[i].ID]; found {
			current := proof
			values[i].Proof = &current
		}
	}
	return nil
}

// translationHistoryQuery joins the owning source and page so a saved record reports the project of
// its actual ownership chain. Every joined table carries a fixed alias, so selected columns and
// join conditions never depend on an alias assigned later. The source is always part of the
// predicate; a non-zero record ID additionally scopes the same selector to one saved record of that
// source.
func translationHistoryQuery(sourceID, recordID int64, limit int) *entsql.Selector {
	query := entsql.Dialect(dialect.Postgres).Select().
		From(entsql.Table(translation.Table).As("t"))
	sourceRow := entsql.Table(source.Table).As("s")
	pageRow := entsql.Table(page.Table).As("p")
	sourceRow.SetDialect(dialect.Postgres)
	pageRow.SetDialect(dialect.Postgres)
	query.Select(
		query.C(translation.FieldID),
		query.C(translation.FieldSourceID),
		query.C(translation.FieldContent),
		query.C(translation.FieldCreatedBy),
		query.C(translation.FieldCreatorName),
		query.C(translation.FieldCreatedAt),
	)
	query.Join(sourceRow).On(query.C(translation.FieldSourceID), sourceRow.C(source.FieldID))
	query.Join(pageRow).On(sourceRow.C(source.FieldPageID), pageRow.C(page.FieldID))
	query.AppendSelectAs(pageRow.C(page.FieldProjectID), "project_id")
	query.Where(entsql.EQ(query.C(translation.FieldSourceID), sourceID))
	if recordID != 0 {
		query.Where(entsql.EQ(query.C(translation.FieldID), recordID))
	}
	query.OrderBy(entsql.Desc(query.C(translation.FieldID)))
	return query.Limit(limit)
}

// proofHistoryQuery is the independent proofreading counterpart; it never reads translations.
func proofHistoryQuery(sourceID, recordID int64, limit int) *entsql.Selector {
	query := entsql.Dialect(dialect.Postgres).Select().
		From(entsql.Table(proof.Table).As("t"))
	sourceRow := entsql.Table(source.Table).As("s")
	pageRow := entsql.Table(page.Table).As("p")
	sourceRow.SetDialect(dialect.Postgres)
	pageRow.SetDialect(dialect.Postgres)
	query.Select(
		query.C(proof.FieldID),
		query.C(proof.FieldSourceID),
		query.C(proof.FieldContent),
		query.C(proof.FieldCreatedBy),
		query.C(proof.FieldCreatorName),
		query.C(proof.FieldCreatedAt),
	)
	query.Join(sourceRow).On(query.C(proof.FieldSourceID), sourceRow.C(source.FieldID))
	query.Join(pageRow).On(sourceRow.C(source.FieldPageID), pageRow.C(page.FieldID))
	query.AppendSelectAs(pageRow.C(page.FieldProjectID), "project_id")
	query.Where(entsql.EQ(query.C(proof.FieldSourceID), sourceID))
	if recordID != 0 {
		query.Where(entsql.EQ(query.C(proof.FieldID), recordID))
	}
	query.OrderBy(entsql.Desc(query.C(proof.FieldID)))
	return query.Limit(limit)
}

func translationHistory(ctx context.Context, db postgres.DBTX, sourceID, recordID int64, limit int) ([]editing.Translation, error) {
	rows, err := postgres.EntMany[struct {
		ID          int64  `db:"id"`
		ProjectID   int64  `db:"project_id"`
		SourceID    int64  `db:"source_id"`
		Content     string `db:"content"`
		CreatedBy   *int64 `db:"created_by"`
		CreatorName string `db:"creator_name"`
		CreatedAt   *int64 `db:"created_at"`
	}](ctx, db, translationHistoryQuery(sourceID, recordID, limit))
	if err != nil {
		return nil, err
	}
	values := make([]editing.Translation, 0, len(rows))
	for _, row := range rows {
		values = append(values, editing.Translation{
			ID:          row.ID,
			ProjectID:   row.ProjectID,
			SourceID:    row.SourceID,
			Content:     row.Content,
			CreatedBy:   row.CreatedBy,
			CreatorName: row.CreatorName,
			CreatedAt:   postgres.TimePointer(row.CreatedAt),
		})
	}
	return values, nil
}

func proofHistory(ctx context.Context, db postgres.DBTX, sourceID, recordID int64, limit int) ([]editing.Proof, error) {
	rows, err := postgres.EntMany[struct {
		ID          int64  `db:"id"`
		ProjectID   int64  `db:"project_id"`
		SourceID    int64  `db:"source_id"`
		Content     string `db:"content"`
		CreatedBy   *int64 `db:"created_by"`
		CreatorName string `db:"creator_name"`
		CreatedAt   *int64 `db:"created_at"`
	}](ctx, db, proofHistoryQuery(sourceID, recordID, limit))
	if err != nil {
		return nil, err
	}
	values := make([]editing.Proof, 0, len(rows))
	for _, row := range rows {
		values = append(values, editing.Proof{
			ID:          row.ID,
			ProjectID:   row.ProjectID,
			SourceID:    row.SourceID,
			Content:     row.Content,
			CreatedBy:   row.CreatedBy,
			CreatorName: row.CreatorName,
			CreatedAt:   postgres.TimePointer(row.CreatedAt),
		})
	}
	return values, nil
}

// translationRecords lists the retained saved texts of one source, newest first.
func translationRecords(ctx context.Context, db postgres.DBTX, sourceID int64) ([]editing.Translation, error) {
	return translationHistory(ctx, db, sourceID, 0, 5)
}

// proofRecords lists the retained saved proofreading texts of one source, newest first.
func proofRecords(ctx context.Context, db postgres.DBTX, sourceID int64) ([]editing.Proof, error) {
	return proofHistory(ctx, db, sourceID, 0, 5)
}

// translationRecord reads one saved text that belongs to the named source. Both identifiers must
// match, so a record of another source can never be restored through this command.
func translationRecord(ctx context.Context, db postgres.DBTX, sourceID, id int64) (editing.Translation, error) {
	values, err := translationHistory(ctx, db, sourceID, id, 1)
	if err != nil {
		return editing.Translation{}, err
	}
	if len(values) == 0 {
		return editing.Translation{}, pgx.ErrNoRows
	}
	return values[0], nil
}

func proofRecord(ctx context.Context, db postgres.DBTX, sourceID, id int64) (editing.Proof, error) {
	values, err := proofHistory(ctx, db, sourceID, id, 1)
	if err != nil {
		return editing.Proof{}, err
	}
	if len(values) == 0 {
		return editing.Proof{}, pgx.ErrNoRows
	}
	return values[0], nil
}

// Source reads one original text line with its newest saved texts: reading never applies the
// writeability rules of an edit.
func (r *EditingRepository) Source(ctx context.Context, id int64) (editing.Source, error) {
	var value editing.Source
	err := pgx.BeginTxFunc(ctx, r.db, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		row, err := postgres.ORM(tx).SourceDetail.Query().Where(sourcedetail.IDEQ(id)).Only(ctx)
		if err != nil {
			return err
		}
		values := []editing.Source{sourceValue(row)}
		if err = attachCurrentTexts(ctx, tx, values); err != nil {
			return err
		}
		value = values[0]
		return nil
	})
	return value, postgres.StorageError(err)
}

// Translations lists the retained saved texts of one source, newest first; a source without saved
// text is an empty list rather than an error.
func (r *EditingRepository) Translations(ctx context.Context, sourceID int64) ([]editing.Translation, error) {
	values, err := translationRecords(ctx, r.db, sourceID)
	if err != nil {
		return nil, postgres.StorageError(err)
	}
	return values, nil
}
