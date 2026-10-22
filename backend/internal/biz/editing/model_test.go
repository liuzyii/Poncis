package editing

import (
	"errors"
	"strings"
	"testing"

	"poncis/backend/internal/biz"
)

func TestTranslationRejectsAnArchivedSource(t *testing.T) {
	source := SourcePage{Source: Source{ID: 1, ProjectID: 2, PageID: 3}, ProjectArchived: true}
	_, err := source.SaveTranslation(biz.Actor{ID: 4}, "text")
	var failure *biz.Error
	if !errors.As(err, &failure) || failure.Code != biz.CodeConflict {
		t.Fatalf("archived source: want conflict, got %v", err)
	}
}

func TestBodyLimitCountsCharactersAndPreservesInput(t *testing.T) {
	pair := SourcePage{Source: Source{ID: 1, ProjectID: 2, PageID: 3}}
	for _, character := range []string{"a", "日", "𠮷"} {
		t.Run(character, func(t *testing.T) {
			// Include whitespace and CRLF at the exact shared limit; saving never trims them.
			body := " \r\n" + strings.Repeat(character, MaxBodyCharacters-3)
			translation, err := pair.SaveTranslation(biz.Actor{ID: 4}, body)
			if err != nil || translation.Content != body {
				t.Fatalf("valid translation was rejected or rewritten: %v", err)
			}
			source := Source{Raw: body, Requirement: "required"}
			if err := source.Validate(); err != nil {
				t.Fatalf("valid original was rejected: %v", err)
			}
			if _, err := pair.SaveTranslation(biz.Actor{ID: 4}, body+character); err == nil {
				t.Fatal("translation above the character limit was accepted")
			}
			source.Raw += character
			if err := source.Validate(); err == nil {
				t.Fatal("original above the character limit was accepted")
			}
		})
	}
}
