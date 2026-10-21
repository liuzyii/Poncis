// Package editing owns the shared current text and proofreading rules.
package editing

import (
	"time"
	"unicode/utf8"

	"poncis/backend/internal/biz"
)

// MaxBodyCharacters counts Unicode code points for both originals and translations.
// A character has the same cost regardless of its UTF-8 or UTF-16 representation.
const MaxBodyCharacters = 1000

// Translation is one saved translation record of a source. The project is derived from the owning
// source; nullable bylines and times retain their actual absence and no synthetic defaults are
// added.
type Translation struct {
	ID          int64
	ProjectID   int64
	SourceID    int64
	Content     string
	CreatedBy   *int64
	CreatorName string
	CreatedAt   *time.Time
}

// SaveTranslation constructs the next saved text of this source. The current record keeps its own identity and
// byline: a save never rewrites an earlier record, and its author and time belong to this
// operation. The stored time is assigned by the database when the record is inserted.
func (p SourcePage) SaveTranslation(actor biz.Actor, content string) (Translation, error) {
	if utf8.RuneCountInString(content) > MaxBodyCharacters {
		return Translation{}, &biz.Error{Code: biz.CodeInvalid, Message: "每条译文最多允许 1,000 个字符，请缩短内容后保存。"}
	}
	if err := p.Writable(); err != nil {
		return Translation{}, err
	}
	byline := actor.ID
	return Translation{
		ProjectID: p.Source.ProjectID,
		SourceID:  p.Source.ID,
		Content:   content,
		CreatedBy: &byline,
	}, nil
}
