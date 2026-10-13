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
	ID             int64
	ProjectID      int64
	FileVersionID  int64
	TextVersion    int64
	Archived       bool
	FileArchived   bool
	CurrentVersion bool
}

// Writable is shared by translation edits and proofreading of the current original.
func (s SourceState) Writable() error {
	if s.Archived || s.FileArchived || !s.CurrentVersion {
		return &biz.Error{Code: biz.CodeConflict, Message: "Original text is archived or no longer current"}
	}
	return nil
}

// Translation is the one shared current translation for a source and target.
// Nullable bylines and times retain their actual absence; no synthetic defaults are added.
type Translation struct {
	ID                int64
	ProjectID         int64
	SourceID          int64
	TargetID          int64
	ContributorID     int64
	Content           string
	Selected          bool
	SelectorID        *int64
	SelectedAt        *time.Time
	SourceTextVersion int64
	Version           int64
	UpdatedBy         *int64
	CreatedAt         *time.Time
	UpdatedAt         *time.Time
}

// WithoutProofreading clears the confirmation and its attribution together.
func (t Translation) WithoutProofreading() Translation {
	t.Selected, t.SelectorID, t.SelectedAt = false, nil, nil
	return t
}

// Pair contains a locked source/target and the optional current translation.
// Exists distinguishes an absent row from an existing translation with empty content.
type Pair struct {
	Source          SourceState
	TargetID        int64
	TargetProjectID int64
	Current         Translation
	Exists          bool
}

// Save applies a human last-write-wins edit. Content/source changes clear proofreading;
// identical saves preserve it. Attribution and the original contributor remain distinct.
func (p Pair) Save(actor biz.Actor, content string) (Translation, error) {
	if utf8.RuneCountInString(content) > MaxBodyCharacters {
		return Translation{}, &biz.Error{Code: biz.CodeInvalid, Message: "每条译文最多允许 1,000 个字符，请缩短内容后保存。"}
	}
	if p.TargetProjectID != p.Source.ProjectID {
		return Translation{}, &biz.Error{Code: biz.CodeInvalid, Message: "Target does not belong to this project"}
	}
	if err := p.Source.Writable(); err != nil {
		return Translation{}, err
	}
	byline := actor.ID
	if !p.Exists {
		// The first save creates the shared row and names its contributor; the database owns
		// created_at, updated_at and version.
		return Translation{
			ProjectID:         p.Source.ProjectID,
			SourceID:          p.Source.ID,
			TargetID:          p.TargetID,
			ContributorID:     actor.ID,
			Content:           content,
			SourceTextVersion: p.Source.TextVersion,
			UpdatedBy:         &byline,
		}, nil
	}
	// Every translator shares one row, so an edit never depends on who wrote it first: the
	// contributor byline stays, the last writer is recorded separately.
	next := p.Current
	changed := next.Content != content || next.SourceTextVersion != p.Source.TextVersion
	next.Content = content
	next.SourceTextVersion = p.Source.TextVersion
	next.UpdatedBy = &byline
	if changed {
		next = next.WithoutProofreading()
	}
	return next, nil
}
