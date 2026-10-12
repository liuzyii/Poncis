package data

import (
	"context"

	"poncis/backend/internal/biz/editing"
	"poncis/backend/internal/data/ent/source"
	"poncis/backend/internal/data/ent/sourcehistory"
	"poncis/backend/internal/data/ent/target"
	"poncis/backend/internal/data/ent/translation"
	"poncis/backend/internal/data/ent/translationhistory"
	"poncis/backend/internal/data/postgres"
)

// Source reads one original text line, archived or historical included: reading never applies the
// writeability rules of an edit.
func (r *EditingRepository) Source(ctx context.Context, id int64) (editing.Source, error) {
	row, err := postgres.ORM(r.db).Source.Query().Where(source.IDEQ(id)).Only(ctx)
	if err != nil {
		return editing.Source{}, storageError(err)
	}
	return sourceValue(row), nil
}

// Translation reads the shared current translation of one source and target.
func (r *EditingRepository) Translation(ctx context.Context, id int64) (editing.Translation, error) {
	row, err := postgres.ORM(r.db).Translation.Query().Where(translation.IDEQ(id)).Only(ctx)
	if err != nil {
		return editing.Translation{}, storageError(err)
	}
	return translationValue(row), nil
}

// TargetProject reports the project a target belongs to, so the business layer can compare it with
// the project of the original text.
func (r *EditingRepository) TargetProject(ctx context.Context, id int64) (int64, error) {
	projectID, err := targetProject(ctx, r.db, id)
	return projectID, storageError(err)
}

func targetProject(ctx context.Context, db postgres.DBTX, id int64) (int64, error) {
	row, err := postgres.ORM(db).Target.Query().
		Where(target.IDEQ(id)).
		Select(target.FieldProjectID).
		Only(ctx)
	if err != nil {
		return 0, err
	}
	return row.ProjectID, nil
}

// Translations lists the one shared current row of a source and target; an absent row is an empty
// list rather than an error.
func (r *EditingRepository) Translations(ctx context.Context, sourceID int64, targetID int64) ([]editing.Translation, error) {
	rows, err := postgres.ORM(r.db).Translation.Query().
		Where(translation.SourceIDEQ(sourceID), translation.TargetIDEQ(targetID)).
		Order(translation.ByID()).
		All(ctx)
	if err != nil {
		return nil, storageError(err)
	}
	values := make([]editing.Translation, 0, len(rows))
	for _, row := range rows {
		values = append(values, translationValue(row))
	}
	return values, nil
}

// SourceHistory lists the revisions of one original text line, oldest first. An existing line
// without revisions is an empty history.
func (r *EditingRepository) SourceHistory(ctx context.Context, id int64) ([]editing.SourceRevision, error) {
	rows, err := postgres.ORM(r.db).SourceHistory.Query().
		Where(sourcehistory.SourceIDEQ(id)).
		Order(sourcehistory.ByID()).
		Limit(5).
		All(ctx)
	if err != nil {
		return nil, storageError(err)
	}
	values := make([]editing.SourceRevision, 0, len(rows))
	for _, row := range rows {
		values = append(values, editing.SourceRevision{
			ID:             row.ID,
			SourceID:       row.SourceID,
			Content:        row.Content,
			X:              row.X,
			Y:              row.Y,
			PositionType:   row.PositionType,
			LineBreakAfter: row.LineBreakAfter,
			SourceVersion:  row.SourceVersion,
			EditorName:     row.EditorName,
			OccurredAt:     row.OccurredAt,
			RecordedAt:     row.RecordedAt,
		})
	}
	return values, nil
}

// TranslationHistory lists the revisions of one shared translation, oldest first. Import evidence
// of the old data is not part of a business revision and is not projected here.
func (r *EditingRepository) TranslationHistory(ctx context.Context, id int64) ([]editing.TranslationRevision, error) {
	rows, err := postgres.ORM(r.db).TranslationHistory.Query().
		Where(translationhistory.TranslationIDEQ(id)).
		Order(translationhistory.ByID()).
		Limit(5).
		All(ctx)
	if err != nil {
		return nil, storageError(err)
	}
	values := make([]editing.TranslationRevision, 0, len(rows))
	for _, row := range rows {
		values = append(values, editing.TranslationRevision{
			ID:                 row.ID,
			TranslationID:      row.TranslationID,
			Content:            row.Content,
			Selected:           row.Selected,
			TranslationVersion: row.TranslationVersion,
			EditorName:         row.EditorName,
			OccurredAt:         row.OccurredAt,
			RecordedAt:         row.RecordedAt,
			TaskID:             row.TaskID,
		})
	}
	return values, nil
}
