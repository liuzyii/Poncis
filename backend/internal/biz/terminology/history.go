package terminology

import (
	"context"
	"time"
)

// Revision snapshots the term and its editor name at the time it was stored.
type Revision struct {
	ID         int64
	TermID     int64
	Source     string
	Target     string
	Tip        string
	EditorName string
	Version    int64
	RecordedAt time.Time
}

// History lists the retained snapshots oldest first. A missing term is not found;
// an existing term without recorded snapshots has an empty history.
func (s *Service) History(ctx context.Context, id int64) ([]Revision, error) {
	if _, err := s.repository.Term(ctx, id); err != nil {
		return nil, err
	}
	return s.repository.History(ctx, id)
}
