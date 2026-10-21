package editing

import (
	"context"
)

type Reader interface {
	Proofs(context.Context, int64) ([]Proof, error)
	Source(context.Context, int64) (Source, error)
	Translations(context.Context, int64) ([]Translation, error)
	PageDetails(context.Context, int64) (PageDetails, error)
	Pages(context.Context, int64) ([]Page, error)
	Page(context.Context, int64) (Page, error)
	PageSources(context.Context, int64) ([]Source, error)
	Comments(context.Context, int64) ([]Comment, error)
	Comment(context.Context, int64) (Comment, error)
	Progress(context.Context, ProgressQuery) (Progress, error)
}

// Translations lists the retained saved texts of one source, newest first. A missing source is not
// found; a source without saved text has an empty list.
func (s *Service) Translations(ctx context.Context, sourceID int64) ([]Translation, error) {
	if _, err := s.repository.Source(ctx, sourceID); err != nil {
		return nil, err
	}
	return s.repository.Translations(ctx, sourceID)
}
