package editing

import (
	"context"

	"poncis/backend/internal/biz/editing"
)

// TranslationRecord reads one saved text of the named source. Both identifiers must match, so a
// record of another source can never be restored through this command.
func (w *editingWriter) TranslationRecord(ctx context.Context, sourceID int64, id int64) (editing.Translation, error) {
	return translationRecord(ctx, w.tx, sourceID, id)
}

// ProofRecord reads one saved proofreading text of the named source; the same identity check keeps
// a restore scoped to its own source.
func (w *editingWriter) ProofRecord(ctx context.Context, sourceID int64, id int64) (editing.Proof, error) {
	return proofRecord(ctx, w.tx, sourceID, id)
}
