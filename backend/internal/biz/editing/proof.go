package editing

import (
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

// SaveProof constructs the next independent proofreading record for both ordinary saves and restores.
// The caller decides whether unchanged content needs a new record.
func (p SourcePage) SaveProof(actor biz.Actor, content string) (Proof, error) {
	if utf8.RuneCountInString(content) > MaxBodyCharacters {
		return Proof{}, &biz.Error{Code: biz.CodeInvalid, Message: "每条校对最多允许 1,000 个字符，请缩短内容后保存。"}
	}
	if err := p.Writable(); err != nil {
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
