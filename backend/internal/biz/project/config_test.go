package project

import (
	"strings"
	"testing"
)

func TestMetadataLimitsCountUnicodeCharacters(t *testing.T) {
	for _, character := range []string{"a", "中", "🙂"} {
		t.Run(character, func(t *testing.T) {
			work := Work{Name: strings.Repeat(character, 200), Description: strings.Repeat(character, 10000), SourceLanguage: "ja", TargetLanguage: "zh-CN"}
			if err := work.Validate(); err != nil {
				t.Fatal("valid name and description rejected", err)
			}
			for _, field := range []string{"name", "description"} {
				oversized := work
				if field == "name" {
					oversized.Name += character
				} else {
					oversized.Description += character
				}
				if err := oversized.Validate(); err == nil {
					t.Fatal("oversized project set accepted", field)
				}
			}
			chapter := Chapter{Name: work.Name, Description: work.Description, SourceLanguage: "ja", Status: "active"}
			if err := chapter.Validate(); err != nil {
				t.Fatal("valid chapter metadata rejected", err)
			}
			for _, field := range []string{"name", "description"} {
				oversized := chapter
				if field == "name" {
					oversized.Name += character
				} else {
					oversized.Description += character
				}
				if err := oversized.Validate(); err == nil {
					t.Fatal("oversized chapter accepted", field)
				}
			}
		})
	}
}
