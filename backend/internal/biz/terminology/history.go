package terminology

import (
	"context"
)

// Revision is the same stored Term record: append-only saves keep every revision as a row of the
// natural group, so history needs no separate snapshot type.
type Revision = Term

// History lists the retained records of the term's natural group oldest first. Any record of the
// group names the same key, so an older identifier still answers with the shared history.
func (s *Service) History(ctx context.Context, id int64) ([]Revision, error) {
	return s.repository.History(ctx, id)
}
