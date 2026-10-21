package editing

import (
	"errors"
	"strings"
	"testing"

	"poncis/backend/internal/biz"
)

func TestHumanSaveRejectsUnwritableSource(t *testing.T) {
	base := SourcePage{Source: Source{ID: int64(466561496), ProjectID: int64(4106060478), PageID: 811477331}}
	for _, tc := range []struct {
		name    string
		change  func(*SourcePage)
		content string
		code    biz.Code
	}{
		{"archived page", func(p *SourcePage) { p.ProjectArchived = true }, "text", biz.CodeConflict},
		{"oversize characters", func(*SourcePage) {}, strings.Repeat("日", MaxBodyCharacters+1), biz.CodeInvalid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pair := base
			tc.change(&pair)
			_, err := pair.SaveTranslation(biz.Actor{ID: int64(358608495)}, tc.content)
			var failure *biz.Error
			if !errors.As(err, &failure) || failure.Code != tc.code {
				t.Fatalf("want %s, got %v", tc.code, err)
			}
		})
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
