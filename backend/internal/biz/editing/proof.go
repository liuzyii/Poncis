package editing

import (
	"context"
	"time"
)

// Proof is one saved proofreading record, independent of the raw text and translation. The project
// is derived from the owning source.
type Proof struct {
	ID          int64
	ProjectID   int64
	SourceID    int64
	Content     string
	CreatedBy   *int64
	CreatorName string
	CreatedAt   *time.Time
}

// ProofPair is the locked source, target ownership and optional newest saved proofreading text.
type ProofPair struct {
	Source  SourceState
	Current Proof
	Exists  bool
}

// ProofWriter participates in the same entry/page transaction as raw text and translation. A record
// read for restore must belong to the named source.
type ProofWriter interface {
	LoadProofForSource(context.Context, int64) (ProofPair, error)
	StoreProof(context.Context, Proof) (Proof, error)
	ProofRecord(context.Context, int64, int64) (Proof, error)
}
