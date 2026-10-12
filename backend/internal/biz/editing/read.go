package editing

import (
	"context"
	"time"

	"poncis/backend/internal/biz"
)

// Revision projections are business history, independent of old-data import evidence.
type SourceRevision struct {
	ID             int64
	SourceID       int64
	Content        string
	X              *float64
	Y              *float64
	PositionType   *string
	LineBreakAfter *bool
	SourceVersion  *int64
	EditorName     string
	OccurredAt     *time.Time
	RecordedAt     time.Time
}
type TranslationRevision struct {
	ID                 int64
	TranslationID      int64
	Content            string
	Selected           *bool
	TranslationVersion *int64
	EditorName         string
	OccurredAt         *time.Time
	RecordedAt         time.Time
	TaskID             *int64
}
type Reader interface {
	Source(context.Context, int64) (Source, error)
	Translation(context.Context, int64) (Translation, error)
	TargetProject(context.Context, int64) (int64, error)
	Translations(context.Context, int64, int64) ([]Translation, error)
	SourceHistory(context.Context, int64) ([]SourceRevision, error)
	TranslationHistory(context.Context, int64) ([]TranslationRevision, error)
}

// Source reads one original text line for display, archived and historical pages included.
func (s *Service) Source(ctx context.Context, id int64) (Source, error) {
	return s.repository.Source(ctx, id)
}

// Translation reads the shared current translation of one source and target.
func (s *Service) Translation(ctx context.Context, id int64) (Translation, error) {
	return s.repository.Translation(ctx, id)
}

// Translations lists the shared current translation of a source and its target. The target must
// belong to the project of the original text; a missing source or target is not found.
func (s *Service) Translations(ctx context.Context, sourceID int64, targetID int64) ([]Translation, error) {
	value, err := s.repository.Source(ctx, sourceID)
	if err != nil {
		return nil, err
	}
	projectID, err := s.repository.TargetProject(ctx, targetID)
	if err != nil {
		return nil, err
	}
	if projectID != value.ProjectID {
		return nil, &biz.Error{Code: biz.CodeInvalid, Message: "Target does not belong to this project"}
	}
	return s.repository.Translations(ctx, sourceID, targetID)
}

// SourceHistory lists the revisions of an existing original text line. An unknown line is not
// found; a line without revisions has an empty history.
func (s *Service) SourceHistory(ctx context.Context, id int64) ([]SourceRevision, error) {
	if _, err := s.repository.Source(ctx, id); err != nil {
		return nil, err
	}
	return s.repository.SourceHistory(ctx, id)
}

// TranslationHistory lists the revisions of an existing shared translation. An unknown row is not
// found; a row without revisions has an empty history.
func (s *Service) TranslationHistory(ctx context.Context, id int64) ([]TranslationRevision, error) {
	if _, err := s.repository.Translation(ctx, id); err != nil {
		return nil, err
	}
	return s.repository.TranslationHistory(ctx, id)
}
