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

// SourceState is the state required to save a translation, including its page's writeability.
// It is not a database row, an authorization decision, or a HTTP response.
type SourceState struct {
	ID              int64
	ProjectID       int64
	PageID          int64
	ProjectArchived bool
}

// Writable is shared by translation edits and proofreading of the current original.
func (s SourceState) Writable() error {
	if s.ProjectArchived {
		return &biz.Error{Code: biz.CodeConflict, Message: "Project is archived"}
	}
	return nil
}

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

// Pair contains a locked source/target and the optional current translation.
// Exists distinguishes an absent row from an existing translation with empty content.
type Pair struct {
	Source SourceState

	Current Translation
	Exists  bool
}

// Save appends the next saved text of this source. The current record keeps its own identity and
// byline: a save never rewrites an earlier record, and its author and time belong to this
// operation. The stored time is assigned by the database when the record is inserted.
func (p Pair) Save(actor biz.Actor, content string) (Translation, error) {
	if utf8.RuneCountInString(content) > MaxBodyCharacters {
		return Translation{}, &biz.Error{Code: biz.CodeInvalid, Message: "每条译文最多允许 1,000 个字符，请缩短内容后保存。"}
	}
	if err := p.Source.Writable(); err != nil {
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
