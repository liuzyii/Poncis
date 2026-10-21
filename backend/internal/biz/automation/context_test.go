package automation

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestBoundContextPreservesCapturedInputWhileApplyingItsBudgets(t *testing.T) {
	input := TranslationContext{
		Project: ProjectContext{
			Name: strings.Repeat("界", 400), Description: strings.Repeat("a", 12001),
		},
		CurrentPage: PageContext{Path: strings.Repeat("a", 2001), Sources: []ContextLine{{
			SourceID: 1, Content: strings.Repeat("界", 3000), Translation: strings.Repeat("界", 6000),
		}}},
		AdjacentPages: []PageContext{{Path: strings.Repeat("a", 2001), Sources: []ContextLine{{
			SourceID: 2, Content: strings.Repeat("界", 3000), Translation: strings.Repeat("界", 6000),
		}}}},
	}
	before, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	bounded := boundContext(input)
	if !bounded.Truncated || !bounded.CurrentPage.Truncated || !bounded.AdjacentPages[0].Truncated ||
		len(bounded.CurrentPage.Sources[0].Content) != 8190 ||
		len(bounded.CurrentPage.Sources[0].Translation) != 16383 {
		t.Fatal("context caps or truncation report changed", bounded)
	}
	if line := input.CurrentPage.Sources[0].Bounded(); !reflect.DeepEqual(line, bounded.CurrentPage.Sources[0]) {
		t.Fatal("repository reference bounds differ from the model context", line)
	}
	size := len(bounded.Project.Name) + len(bounded.Project.Description)
	for _, page := range append([]PageContext{bounded.CurrentPage}, bounded.AdjacentPages...) {
		size += len(page.Path)
		for _, line := range page.Sources {
			size += len(line.Content) + len(line.Translation)
			if !utf8.ValidString(line.Content) || !utf8.ValidString(line.Translation) {
				t.Fatal("page prose was truncated inside a rune")
			}
		}
	}
	if size > contextTextBudget || !reflect.DeepEqual(boundContext(input), bounded) {
		t.Fatal("context budget or repeatable snapshot projection was lost", size)
	}
	after, _ := json.Marshal(input)
	if !bytes.Equal(before, after) {
		t.Fatal("budgeting rewrote the captured input")
	}
	bounded.CurrentPage.Sources[0].Content = "changed"
	bounded.AdjacentPages[0].Path = "changed"
	bounded.AdjacentPages[0].Sources[0].Translation = "changed"
	after, _ = json.Marshal(input)
	if !bytes.Equal(before, after) {
		t.Fatal("bounded reference still shares its mutable prose with the captured input")
	}
}

func TestBoundContextKeepsEntryCapsAndEmptyShape(t *testing.T) {
	input := TranslationContext{
		Project:       ProjectContext{},
		CurrentPage:   PageContext{Sources: make([]ContextLine, 3001)},
		AdjacentPages: []PageContext{{Sources: make([]ContextLine, 201)}},
	}
	bounded := boundContext(input)
	if len(bounded.CurrentPage.Sources) != 3000 || len(bounded.AdjacentPages[0].Sources) != 200 ||
		!bounded.Truncated || !bounded.CurrentPage.Truncated || !bounded.AdjacentPages[0].Truncated {
		t.Fatal("entry caps or their truncation flags changed")
	}
	if len(input.CurrentPage.Sources) != 3001 || len(input.AdjacentPages[0].Sources) != 201 || input.AdjacentPages[0].Truncated {
		t.Fatal("entry caps changed the captured slices")
	}
	for _, empty := range []TranslationContext{
		{},
		{Project: ProjectContext{}, CurrentPage: PageContext{Sources: []ContextLine{}}, AdjacentPages: []PageContext{}},
	} {
		if !reflect.DeepEqual(boundContext(empty), empty) {
			t.Fatal("budgeting changed a nil or empty snapshot shape")
		}
	}
}
