package automation

import (
	"strings"
	"testing"

	"poncis/backend/internal/biz/editing"
)

func TestSavedOriginalTranslationValidationRejectsUnusableAnswers(t *testing.T) {
	const sourceID int64 = 7
	input := Input{Sources: []SourceInput{{Source: editing.Source{ID: sourceID}}}}
	item := Item{ItemKey: "line", SourceID: new(sourceID), Translation: "译文"}
	if err := validateResult(input, ModelResult{Items: []Item{item}}); err != nil {
		t.Fatal(err)
	}
	if err := validateResult(input, ModelResult{}); err != nil {
		t.Fatal("a partial answer is allowed to omit a source", err)
	}
	for _, tc := range []struct {
		name string
		item Item
	}{
		{"unknown source", Item{ItemKey: "line", SourceID: new(sourceID + 1), Translation: "译文"}},
		{"new line", Item{ItemKey: "line", Translation: "译文"}},
		{"blank translation", Item{ItemKey: "line", SourceID: new(sourceID), Translation: " \n　"}},
		{"original rewrite", Item{ItemKey: "line", SourceID: new(sourceID), Translation: "译文", Content: new("原文")}},
		{"marker rewrite", Item{ItemKey: "line", SourceID: new(sourceID), Translation: "译文", X: new(0.2)}},
		{"oversized translation", Item{ItemKey: "line", SourceID: new(sourceID), Translation: strings.Repeat("文", editing.MaxBodyCharacters+1)}},
		{"empty key", Item{SourceID: new(sourceID), Translation: "译文"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := validateResult(input, ModelResult{Items: []Item{tc.item}}); err == nil {
				t.Fatal("unusable saved-original answer accepted")
			}
		})
	}
	duplicate := ModelResult{Items: []Item{
		{ItemKey: "first", SourceID: new(sourceID), Translation: "译文"},
		{ItemKey: "second", SourceID: new(sourceID), Translation: "另一个译文"},
	}}
	if err := validateResult(input, duplicate); err == nil {
		t.Fatal("the same saved original was answered twice")
	}
}

func TestTranslationBodyLimitPreservesUnicodeAndWhitespace(t *testing.T) {
	input := Input{Sources: []SourceInput{{Source: editing.Source{ID: 7}}}}
	for _, character := range []string{"a", "文", "𠮷"} {
		for _, extra := range []string{"", character} {
			text := " " + strings.Repeat(character, editing.MaxBodyCharacters-4) + "\r\n " + extra
			item := Item{ItemKey: "translation:7", SourceID: new(int64(7)), Translation: text}
			err := validateResult(input, ModelResult{Items: []Item{item}})
			if (err == nil) != (extra == "") || item.Translation != text {
				t.Fatal("translation character boundary or whitespace changed", err)
			}
		}
	}
}
