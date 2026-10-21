package editing

import (
	"context"
	"time"
	"unicode/utf8"

	"poncis/backend/internal/biz"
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

// Save constructs the next independent proofreading record for both ordinary saves and restores.
// The caller decides whether unchanged content needs a new record.
func (p ProofPair) Save(actor biz.Actor, content string) (Proof, error) {
	if utf8.RuneCountInString(content) > MaxBodyCharacters {
		return Proof{}, &biz.Error{Code: biz.CodeInvalid, Message: "每条校对最多允许 1,000 个字符，请缩短内容后保存。"}
	}
	if err := p.Source.Writable(); err != nil {
		return Proof{}, err
	}
	byline := actor.ID
	return Proof{
		ProjectID: p.Source.ProjectID,
		SourceID:  p.Source.ID,
		Content:   content,
		CreatedBy: &byline,
	}, nil
}

// ProofWriter participates in the same entry/page transaction as raw text and translation. A record
// read for restore must belong to the named source.
type ProofWriter interface {
	LoadProofForSource(context.Context, int64) (ProofPair, error)
	StoreProof(context.Context, Proof) (Proof, error)
	ProofRecord(context.Context, int64, int64) (Proof, error)
}
