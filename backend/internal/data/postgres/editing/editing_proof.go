package editing

import (
	"context"

	entsql "entgo.io/ent/dialect/sql"

	"poncis/backend/internal/biz/editing"
	"poncis/backend/internal/data/postgres"
	entmodel "poncis/backend/internal/data/postgres/ent"
	"poncis/backend/internal/data/postgres/ent/proof"
)

// Proofs lists the retained saved proofreading texts of one source, newest first.
func (r *EditingRepository) Proofs(ctx context.Context, sourceID int64) ([]editing.Proof, error) {
	values, err := proofRecords(ctx, r.db, sourceID)
	if err != nil {
		return nil, postgres.StorageError(err)
	}
	return values, nil
}

// LoadProofForSource locks the source and reads its newest saved proofreading record of one
// source. A missing record is answered here rather than passed to the error boundary.
func (w *editingWriter) LoadProofForSource(ctx context.Context, sourceID int64) (editing.ProofPair, error) {
	state, err := w.lockSource(ctx, sourceID)
	if err != nil {
		return editing.ProofPair{}, err
	}
	pair := editing.ProofPair{Source: state}
	current, err := currentProof(ctx, w.tx, sourceID)
	if err != nil {
		if entmodel.IsNotFound(err) {
			return pair, nil
		}
		return pair, err
	}
	pair.Current = current
	pair.Exists = true
	return pair, nil
}

// StoreProof appends one saved proofreading record, keeps the five most recent records of that
// source and publishes the notification in the caller's transaction. The proofreading text never
// replaces the translation, and earlier records are never rewritten.
func (w *editingWriter) StoreProof(ctx context.Context, value editing.Proof) (editing.Proof, error) {
	createdBy := w.actorID
	if value.CreatedBy != nil {
		createdBy = *value.CreatedBy
	}
	client := postgres.ORM(w.tx)
	if err := client.Proof.Create().
		SetSourceID(value.SourceID).
		SetContent(value.Content).
		SetCreatedBy(createdBy).
		SetCreatorName(w.editorName).
		Exec(ctx); err != nil {
		return editing.Proof{}, err
	}
	if err := pruneProofs(ctx, w.tx, value.SourceID); err != nil {
		return editing.Proof{}, err
	}
	stored, err := currentProof(ctx, w.tx, value.SourceID)
	if err != nil {
		return editing.Proof{}, err
	}
	if err = postgres.NotifyEdit(ctx, w.tx, w.actorID, stored.ProjectID, stored.ID, "proof"); err != nil {
		return editing.Proof{}, err
	}
	return stored, nil
}

// pruneProofs keeps the newest five saved proofreading records of one source. The structured
// subquery names the retained identities, so one delete removes the rest without reading them
// first.
func pruneProofs(ctx context.Context, db postgres.DBTX, sourceID int64) error {
	keep := postgres.EntSelect(proof.Table, proof.FieldID).
		Where(entsql.EQ(proof.FieldSourceID, sourceID)).
		OrderBy(entsql.Desc(proof.FieldID)).
		Limit(5)
	_, err := postgres.ORM(db).Proof.Delete().
		Where(proof.SourceIDEQ(sourceID), func(s *entsql.Selector) {
			s.Where(entsql.NotIn(s.C(proof.FieldID), keep))
		}).
		Exec(ctx)
	return err
}
