package automation

import (
	"math"
	"strings"
	"testing"

	"poncis/backend/internal/biz/editing"
)

func TestDiscoveryValidationRejectsUnwritableOriginalBeforeSubmission(t *testing.T) {
	item := Item{ItemKey: "bubble", Content: new("原文"), Translation: "译文", X: new(0.3), Y: new(0.4), PositionType: new("inside")}
	for _, tc := range []struct {
		name   string
		change func(*Item)
	}{
		{"oversized original", func(i *Item) { i.Content = new(strings.Repeat("あ", editing.MaxBodyCharacters+1)) }},
		{"missing original", func(i *Item) { i.Content = nil }},
		{"half marker", func(i *Item) { i.Y = nil }},
		{"not a number", func(i *Item) { i.X = new(math.NaN()) }},
		{"outside page", func(i *Item) { i.Y = new(1.1) }},
		{"invalid marker kind", func(i *Item) { i.PositionType = new("other") }},
		{"existing identity", func(i *Item) { i.SourceID = new(int64(1)) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			invalid := item
			tc.change(&invalid)
			if err := validateResult(Input{InitialPage: true}, ModelResult{Items: []Item{invalid}}); err == nil {
				t.Fatal("unwritable discovery accepted")
			}
		})
	}
	if err := validateResult(Input{InitialPage: true}, ModelResult{Items: []Item{item}}); err != nil {
		t.Fatal(err)
	}
}

func TestAnalysisRetainsOptionalFieldsAndCapturedIdentities(t *testing.T) {
	const id int64 = 9007199254740993
	snapshot := AnalysisSnapshot{Sources: []editing.Source{{ID: id}}}
	// Text-only output has no marker; marker-only output has no original text.
	for _, item := range []Item{
		{ItemKey: "text", SourceID: new(id), Content: new("原文")},
		{ItemKey: "marker", SourceID: new(id), X: new(0.2), Y: new(0.3)},
	} {
		if err := validateAnalysisResult(snapshot, ModelResult{Items: []Item{item}}); err != nil {
			t.Fatal("optional recognition field became required", err)
		}
	}
	for _, items := range [][]Item{
		{{ItemKey: "unknown", SourceID: new(id + 1)}},
		{{ItemKey: "new"}},
		{{ItemKey: "half", SourceID: new(id), X: new(0.2)}},
		{{ItemKey: "first", SourceID: new(id)}, {ItemKey: "second", SourceID: new(id)}},
	} {
		if err := validateAnalysisResult(snapshot, ModelResult{Items: items}); err == nil {
			t.Fatal("invalid recognition answer accepted", items)
		}
	}
}

func TestInitialAnalysisRequiresCompleteDiscovery(t *testing.T) {
	item := Item{ItemKey: "new", Content: new("原文"), X: new(0.2), Y: new(0.3), PositionType: new("inside")}
	for _, tc := range []struct {
		name   string
		change func(*Item)
	}{
		{"missing original", func(i *Item) { i.Content = nil }},
		{"blank original", func(i *Item) { i.Content = new(" \n　") }},
		{"missing marker", func(i *Item) { i.X, i.Y, i.PositionType = nil, nil, nil }},
		{"missing position", func(i *Item) { i.PositionType = nil }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			invalid := item
			tc.change(&invalid)
			if err := validateAnalysisResult(AnalysisSnapshot{InitialPage: true}, ModelResult{Items: []Item{invalid}}); err == nil {
				t.Fatal("initial recognition accepted an item that cannot create an original line")
			}
		})
	}
	if err := validateAnalysisResult(AnalysisSnapshot{InitialPage: true}, ModelResult{Items: []Item{item}}); err != nil {
		t.Fatal(err)
	}
	if err := validateAnalysisResult(AnalysisSnapshot{InitialPage: true}, ModelResult{Items: []Item{}}); err != nil {
		t.Fatal("a page with no readable text must permit an empty result", err)
	}
}

func TestAutomationBodyLimitCountsUnicodeCharactersAndPreservesText(t *testing.T) {
	const sourceID int64 = 1
	for _, workflow := range []string{"discovered original", "discovered translation", "captured translation", "reviewed translation", "discovered analysis", "captured analysis"} {
		t.Run(workflow, func(t *testing.T) {
			for _, character := range []struct{ name, value string }{{"English", "a"}, {"Chinese", "文"}, {"supplementary", "𠮷"}} {
				t.Run(character.name, func(t *testing.T) {
					// Leading/trailing spaces and both line-ending characters are actual body characters.
					body := " " + strings.Repeat(character.value, editing.MaxBodyCharacters-4) + "\r\n "
					for _, extra := range []string{"", character.value} {
						text := body + extra
						item := Item{ItemKey: "line", Content: new("原文"), Translation: "译文", X: new(0.3), Y: new(0.4), PositionType: new("inside")}
						input := Input{InitialPage: true}
						snapshot := AnalysisSnapshot{InitialPage: true}
						var err error
						switch workflow {
						case "discovered original":
							item.Content = &text
							err = validateResult(input, ModelResult{Items: []Item{item}})
						case "discovered translation":
							item.Translation = text
							err = validateResult(input, ModelResult{Items: []Item{item}})
						case "captured translation", "reviewed translation":
							item.SourceID, item.Content, item.Translation = new(sourceID), nil, text
							input = Input{Sources: []SourceInput{{Source: editing.Source{ID: sourceID}}}}
							err = validateTranslationResult(input, ModelResult{Items: []Item{item}}, workflow == "reviewed translation")
						case "discovered analysis", "captured analysis":
							item.Content = &text
							if workflow == "captured analysis" {
								item.SourceID = new(sourceID)
								snapshot = AnalysisSnapshot{Sources: []editing.Source{{ID: sourceID}}}
							}
							err = validateAnalysisResult(snapshot, ModelResult{Items: []Item{item}})
						}
						if (err == nil) != (extra == "") {
							t.Fatalf("character boundary was applied incorrectly: extra=%q, error=%v", extra, err)
						}
						if strings.Contains(workflow, "translation") {
							if item.Translation != text {
								t.Fatal("validation changed translation whitespace or line endings")
							}
						} else if item.Content == nil || *item.Content != text {
							t.Fatal("validation changed original whitespace or line endings")
						}
					}
				})
			}
		})
	}
}
