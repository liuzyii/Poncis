package editing

import (
	"errors"
	"strings"
	"testing"

	"poncis/backend/internal/biz"
)

func TestHumanSaveAppendsNewRecordAndKeepsTheSavedSnapshot(t *testing.T) {
	author := int64(3826485738)
	base := Pair{
		Source: SourceState{ID: 466561496, ProjectID: 4106060478, PageID: 811477331},
		Exists: true,
		Current: Translation{ID: 3419592236, ProjectID: 4106060478, SourceID: 466561496,
			CreatedBy: &author, Content: "旧译文"},
	}
	for _, content := range []string{"旧译文", "新译文", ""} {
		t.Run(content, func(t *testing.T) {
			got, err := base.Save(biz.Actor{ID: int64(3859584638)}, content)
			if err != nil {
				t.Fatal(err)
			}
			if got.ID != 0 || got.SourceID != base.Source.ID || got.ProjectID != base.Source.ProjectID || got.Content != content {
				t.Fatalf("a save must be a new record of the same source: %+v", got)
			}
			if got.CreatedBy == nil || *got.CreatedBy != 3859584638 {
				t.Fatalf("incorrect attribution: %+v", got)
			}
			if base.Current.ID != 3419592236 || base.Current.Content != "旧译文" || *base.Current.CreatedBy != author {
				t.Fatal("Save mutated the loaded snapshot instead of appending")
			}
		})
	}
}

func TestNewSavedTextCanStartEmpty(t *testing.T) {
	pair := Pair{Source: SourceState{ID: int64(466561496), ProjectID: int64(4106060478), PageID: 811477331}}
	got, err := pair.Save(biz.Actor{ID: 358608495}, "")
	if err != nil {
		t.Fatal(err)
	}
	if got.SourceID != 466561496 || got.ProjectID != 4106060478 || got.CreatedBy == nil || *got.CreatedBy != 358608495 || got.Content != "" {
		t.Fatalf("incorrect initial state: %+v", got)
	}
}

func TestHumanSaveRejectsUnwritablePairs(t *testing.T) {
	base := Pair{Source: SourceState{ID: int64(466561496), ProjectID: int64(4106060478), PageID: 811477331}}
	for _, tc := range []struct {
		name    string
		change  func(*Pair)
		content string
		code    biz.Code
	}{
		{"archived page", func(p *Pair) { p.Source.ProjectArchived = true }, "text", biz.CodeConflict},
		{"oversize characters", func(*Pair) {}, strings.Repeat("日", MaxBodyCharacters+1), biz.CodeInvalid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pair := base
			tc.change(&pair)
			_, err := pair.Save(biz.Actor{ID: int64(358608495)}, tc.content)
			var failure *biz.Error
			if !errors.As(err, &failure) || failure.Code != tc.code {
				t.Fatalf("want %s, got %v", tc.code, err)
			}
		})
	}
}

func TestBodyLimitCountsCharactersAndPreservesInput(t *testing.T) {
	pair := Pair{Source: SourceState{ID: 1, ProjectID: 2, PageID: 3}}
	for _, character := range []string{"a", "日", "𠮷"} {
		t.Run(character, func(t *testing.T) {
			// Include whitespace and CRLF at the exact shared limit; saving never trims them.
			body := " \r\n" + strings.Repeat(character, MaxBodyCharacters-3)
			translation, err := pair.Save(biz.Actor{ID: 4}, body)
			if err != nil || translation.Content != body {
				t.Fatalf("valid translation was rejected or rewritten: %v", err)
			}
			source := Source{Raw: body, Requirement: "required"}
			if err := source.Validate(); err != nil {
				t.Fatalf("valid original was rejected: %v", err)
			}
			if _, err := pair.Save(biz.Actor{ID: 4}, body+character); err == nil {
				t.Fatal("translation above the character limit was accepted")
			}
			source.Raw += character
			if err := source.Validate(); err == nil {
				t.Fatal("original above the character limit was accepted")
			}
		})
	}
}
