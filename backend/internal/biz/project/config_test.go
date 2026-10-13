package project

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"poncis/backend/internal/biz"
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
			tag := strings.Repeat(character, 100)
			if tags, err := normalizedTags([]string{tag}); err != nil || !reflect.DeepEqual(tags, []string{tag}) {
				t.Fatal("valid tag text was rejected or changed", tags, err)
			}
			if _, err := normalizedTags([]string{tag + character}); err == nil {
				t.Fatal("oversized tag accepted")
			}
		})
	}
}

type metadataTargetRepository struct {
	ConfigRepository
	value  Target
	stores int
}

func (r *metadataTargetRepository) WithinTarget(ctx context.Context, _, _ int64, run func(TargetWriter) error) error {
	return run(r)
}
func (r *metadataTargetRepository) Target() Target { return r.value }
func (r *metadataTargetRepository) Store(_ context.Context, value Target) (Target, error) {
	r.stores++
	r.value = value
	return value, nil
}
func (*metadataTargetRepository) Notify(context.Context, int64, string) error { return nil }

func TestTargetDescriptionCountsCharactersWithoutChangingTheText(t *testing.T) {
	r := &metadataTargetRepository{value: Target{ID: 1, Version: 2}}
	s, err := NewConfigService(r)
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Repeat("中🙂\r\n ", 2000)
	value, err := s.EditTarget(context.Background(), biz.Actor{ID: 7}, TargetEdit{ID: 1, ExpectedVersion: 2, Description: text})
	if err != nil || value.Description != text || r.stores != 1 {
		t.Fatal("valid Unicode description was rejected or changed", err)
	}
	if _, err := s.EditTarget(context.Background(), biz.Actor{ID: 7}, TargetEdit{ID: 1, ExpectedVersion: 2, Description: text + "🙂"}); err == nil || r.stores != 1 {
		t.Fatal("oversized description reached storage", err, r.stores)
	}
}
