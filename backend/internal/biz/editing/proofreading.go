package editing

import (
	"context"

	"poncis/backend/internal/biz"
)

// RestoreProofCommand names the saved proofreading record and the source it must belong to.
type RestoreProofCommand struct {
	SourceID int64
	RecordID int64
}

func (s *Service) Proofs(ctx context.Context, sourceID int64) ([]Proof, error) {
	if sourceID <= 0 {
		return nil, &biz.Error{Code: biz.CodeInvalid, Message: "source_id is required"}
	}
	return s.repository.Proofs(ctx, sourceID)
}

// RestoreProof appends one saved proofreading record as the newest text of the same source. The
// record must belong to that source; the appended record carries the author and time of this
// operation, and it never writes back to the translation.
func (s *Service) RestoreProof(ctx context.Context, actor biz.Actor, in RestoreProofCommand) (Proof, error) {
	if in.SourceID <= 0 || in.RecordID <= 0 {
		return Proof{}, &biz.Error{Code: biz.CodeInvalid, Message: "source id and record id are required"}
	}
	var stored Proof
	byline := actor.ID
	err := s.repository.Within(ctx, actor.ID, func(w Writer) error {
		record, err := w.ProofRecord(ctx, in.SourceID, in.RecordID)
		if err != nil {
			return err
		}
		pair, err := w.LoadProofForSource(ctx, in.SourceID)
		if err != nil {
			return err
		}
		if err = pair.Source.Writable(); err != nil {
			return err
		}
		stored, err = w.StoreProof(ctx, Proof{
			ProjectID: pair.Source.ProjectID,
			SourceID:  pair.Source.ID,
			Content:   record.Content,
			CreatedBy: &byline,
		})
		return err
	})
	if err != nil {
		return Proof{}, err
	}
	return stored, nil
}
