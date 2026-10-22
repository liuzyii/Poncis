package automation

import (
	"errors"
	"math"
	"reflect"
	"sort"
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

func analysisItem(key string, order int64, sourceID *int64, text string) Item {
	return Item{ItemKey: key, Order: new(order), SourceID: sourceID, Content: new(text),
		X: new(0.2), Y: new(0.3), PositionType: new("inside")}
}

func TestOriginalExtractionRetainsSavedSourcesAndAddsNewOriginalsInReadingOrder(t *testing.T) {
	const id int64 = 9007199254740993
	snapshot := AnalysisSnapshot{Sources: []editing.Source{{ID: id, Raw: "saved"}, {ID: 8}}}
	raw := ModelResult{Items: []Item{
		analysisItem("saved", 1, new(id), " 読めた\n原文 "),
		analysisItem("completed", 2, new(int64(8)), "補った原文"),
		analysisItem("new", 3, nil, "新しい原文"),
	}}
	before := append([]Item{}, raw.Items...)
	result, err := prepareAnalysisResult(AnalysisTask{Snapshot: snapshot, Mode: "text"}, raw)
	if err != nil || len(result.Items) != 3 || result.Items[1].ItemKey != "completed" ||
		result.Items[0].SourceID == nil || *result.Items[0].SourceID != id ||
		deref(result.Items[0].Content) != " 読めた\n原文 " || result.Items[2].SourceID != nil {
		t.Fatal("complete saved identities and new originals were not retained in model order", result, err)
	}
	if result.Items[1].Content == nil || *result.Items[1].Content != "補った原文" || result.Items[0].X == nil ||
		result.Items[0].PositionType == nil || !reflect.DeepEqual(raw.Items, before) {
		t.Fatal("extraction lost content, coordinates or mutated provider output", result, raw)
	}
	for _, items := range [][]Item{nil, {}, {analysisItem("new", 1, nil, "原文")}} {
		if err := (PageAnalysisInput{}).ValidateResult(ModelResult{Items: items}); err != nil {
			t.Fatal("zero-input pages must allow empty output or discovered originals", err)
		}
	}
}

func TestOriginalExtractionRejectsIncompleteIdentitiesOrderAndGeometry(t *testing.T) {
	snapshot := AnalysisSnapshot{Sources: []editing.Source{{ID: 7, Raw: "saved"}}}
	valid := analysisItem("saved", 1, new(int64(7)), "原文")
	for _, tc := range []struct {
		name   string
		change func(*Item)
	}{
		{"unknown source", func(i *Item) { i.SourceID = new(int64(8)) }},
		{"missing original", func(i *Item) { i.Content = nil }},
		{"empty original", func(i *Item) { i.Content = new("") }},
		{"whitespace original", func(i *Item) { i.Content = new(" \n　") }},
		{"translation", func(i *Item) { i.Translation = "译文" }},
		{"missing key", func(i *Item) { i.ItemKey = "" }},
		{"missing order", func(i *Item) { i.Order = nil }},
		{"zero order", func(i *Item) { i.Order = new(int64(0)) }},
		{"out of range order", func(i *Item) { i.Order = new(int64(2)) }},
		{"missing x", func(i *Item) { i.X = nil }},
		{"missing y", func(i *Item) { i.Y = nil }},
		{"missing position", func(i *Item) { i.PositionType = nil }},
		{"invalid x", func(i *Item) { i.X = new(-0.1) }},
		{"invalid y", func(i *Item) { i.Y = new(1.1) }},
		{"out of bounds before rounding", func(i *Item) { i.X = new(1.00004) }},
		{"non finite x", func(i *Item) { i.X = new(math.NaN()) }},
		{"non finite y", func(i *Item) { i.Y = new(math.Inf(1)) }},
		{"invalid position", func(i *Item) { i.PositionType = new("other") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			item := valid
			tc.change(&item)
			if err := (PageAnalysisInput{Sources: providerSources(snapshot.Sources)}).ValidateResult(ModelResult{Items: []Item{item}}); err == nil {
				t.Fatal("invalid full-page extraction accepted", item)
			}
		})
	}
	newItem := analysisItem("new", 2, nil, "新原文")
	for _, tc := range []struct {
		name  string
		items []Item
	}{
		{"missing saved source", []Item{analysisItem("new", 1, nil, "新原文")}},
		{"empty answer", []Item{}},
		{"duplicate source", []Item{valid, analysisItem("same", 2, new(int64(7)), "原文")}},
		{"duplicate item key", []Item{valid, analysisItem("saved", 2, nil, "新原文")}},
		{"duplicate order", []Item{valid, analysisItem("new", 1, nil, "新原文")}},
		{"unordered array", []Item{analysisItem("new", 2, nil, "新原文"), valid}},
		{"blank new original", []Item{valid, analysisItem("new", 2, nil, " \n　")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := prepareAnalysisResult(AnalysisTask{Snapshot: snapshot}, ModelResult{Items: tc.items}); err == nil {
				t.Fatal("incomplete result was silently accepted", tc.items)
			}
		})
	}
	valid.X, valid.Y = new(0.0), new(1.0)
	newItem.PositionType = new("outside")
	if err := (PageAnalysisInput{Sources: providerSources(snapshot.Sources)}).ValidateResult(ModelResult{Items: []Item{valid, newItem}}); err != nil {
		t.Fatal("boundary positions and mixed saved/new originals rejected", err)
	}
}

func TestOriginalExtractionPreservesExistingPositionsAndRelativeOrderWithInsertedOriginals(t *testing.T) {
	snapshot := AnalysisSnapshot{Sources: []editing.Source{
		{ID: 7, Raw: "旧原文", Order: 1, X: new(0.0), Y: new(1.0), PositionType: new("inside")},
		{ID: 8, Raw: "未完成点位", Order: 2, Y: new(0.4)},
	}}
	saved := analysisItem("saved", 1, new(int64(7)), "根据图片更正并补全后的原文")
	saved.X, saved.Y = new(0.0), new(1.0)
	completed := analysisItem("completed", 2, new(int64(8)), "补齐点位的原文")
	completed.Y, completed.PositionType = new(0.4), new("outside")
	discovered := analysisItem("new", 3, nil, "新发现的原文")
	result, err := prepareAnalysisResult(AnalysisTask{Snapshot: snapshot}, ModelResult{Items: []Item{saved, completed, discovered}})
	if err != nil || len(result.Items) != 3 || deref(result.Items[0].Content) != *saved.Content ||
		*result.Items[0].X != 0 || *result.Items[0].Y != 1 || *result.Items[0].Order != 1 ||
		*result.Items[1].X != 0.2 || *result.Items[1].Y != 0.4 || *result.Items[1].PositionType != "outside" ||
		result.Items[2].SourceID != nil || *result.Items[2].Order != 3 {
		t.Fatal("raw correction, missing position completion or appended discovery was rejected", result, err)
	}
	for _, change := range []struct {
		name  string
		apply func([]Item)
	}{
		{"move existing x from zero", func(items []Item) { items[0].X = new(0.1) }},
		{"move existing y", func(items []Item) { items[0].Y = new(0.9) }},
		{"change existing position type", func(items []Item) { items[0].PositionType = new("outside") }},
		{"move existing partial y", func(items []Item) { items[1].Y = new(0.5) }},
		{"discard saved original", func(items []Item) { items[0].Content = new(" \n") }},
		{"swap existing numbers", func(items []Item) { items[0].Order, items[1].Order = new(int64(2)), new(int64(1)) }},
	} {
		t.Run(change.name, func(t *testing.T) {
			items := []Item{saved, completed, discovered}
			change.apply(items)
			if _, err := prepareAnalysisResult(AnalysisTask{Snapshot: snapshot}, ModelResult{Items: items}); err == nil {
				t.Fatal("provider moved or renumbered an existing source", items)
			}
		})
	}
	for _, insertion := range []struct {
		name   string
		orders [3]int64
	}{
		{"before existing", [3]int64{2, 3, 1}},
		{"between existing", [3]int64{1, 3, 2}},
		{"after existing", [3]int64{1, 2, 3}},
	} {
		t.Run(insertion.name, func(t *testing.T) {
			items := []Item{saved, completed, discovered}
			for i, order := range insertion.orders {
				items[i].Order = new(order)
			}
			sort.Slice(items, func(i, j int) bool { return *items[i].Order < *items[j].Order })
			result, err := prepareAnalysisResult(AnalysisTask{Snapshot: snapshot}, ModelResult{Items: items})
			if err != nil || len(result.Items) != 3 || *result.Items[0].Order != 1 || *result.Items[2].Order != 3 {
				t.Fatal("inserting an original in saved relative order was rejected", result, err)
			}
			if result.Items[insertion.orders[0]-1].SourceID == nil || *result.Items[insertion.orders[0]-1].SourceID != 7 ||
				result.Items[insertion.orders[1]-1].SourceID == nil || *result.Items[insertion.orders[1]-1].SourceID != 8 {
				t.Fatal("inserted original displaced saved identities", result)
			}
		})
	}
	if snapshot.Sources[0].Raw != "旧原文" || snapshot.Sources[0].Order != 1 || *snapshot.Sources[0].X != 0 {
		t.Fatal("validation changed the saved input", snapshot.Sources)
	}
}

func TestAutomationBodyLimitCountsUnicodeCharactersAndPreservesText(t *testing.T) {
	const sourceID int64 = 1
	for _, workflow := range []string{"captured translation", "discovered analysis", "captured analysis"} {
		t.Run(workflow, func(t *testing.T) {
			for _, character := range []struct{ name, value string }{{"English", "a"}, {"Chinese", "文"}, {"supplementary", "𠮷"}} {
				t.Run(character.name, func(t *testing.T) {
					// Leading/trailing spaces and both line-ending characters are actual body characters.
					body := " " + strings.Repeat(character.value, editing.MaxBodyCharacters-4) + "\r\n "
					for _, extra := range []string{"", character.value} {
						text := body + extra
						item := analysisItem("line", 1, nil, "原文")
						item.Translation = "译文"
						input := Input{Sources: []SourceInput{{Source: editing.Source{ID: sourceID}}}}
						snapshot := AnalysisSnapshot{InitialPage: true}
						var err error
						switch workflow {
						case "captured translation":
							item.SourceID, item.Content, item.Translation = new(sourceID), nil, text
							item.Order, item.X, item.Y, item.PositionType = nil, nil, nil, nil
							err = validateResult(input, ModelResult{Items: []Item{item}})
						case "discovered analysis", "captured analysis":
							item.Content, item.Translation = &text, ""
							if workflow == "captured analysis" {
								item.SourceID = new(sourceID)
								snapshot = AnalysisSnapshot{Sources: []editing.Source{{ID: sourceID}}}
							}
							err = (PageAnalysisInput{Sources: providerSources(snapshot.Sources)}).ValidateResult(ModelResult{Items: []Item{item}})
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

func TestValidationStrategiesComposeAndIdentifyTheirOwnFailures(t *testing.T) {
	item := analysisItem("existing:7", 2, new(int64(7)), "private original")
	items := []Item{item}
	// A text-only consumer can use the same text strategy without imposing page order.
	if err := (ValidationRules[[]Item]{originalText{}}).Validate(items); err != nil {
		t.Fatal("unselected reading-order rule was applied", err)
	}
	for _, tc := range []struct {
		validator ResultValidator[[]Item]
		strategy  string
		sourceID  int64
	}{
		{ResultLimit[Item](0), "result_count", 0},
		{readingOrder{}, "reading_order", 7},
		{sourceReferences{}, "source_references", 7},
	} {
		err := (ValidationRules[[]Item]{originalText{}, tc.validator}).Validate(items)
		var failure *ValidationError
		if !errors.As(err, &failure) || !errors.Is(err, ErrInvalidModelOutput) || failure.Strategy != tc.strategy || failure.SourceID != tc.sourceID || failure.Message == "" {
			t.Fatal("strategy did not return its own actionable failure", err)
		}
		if strings.Contains(err.Error(), "private original") {
			t.Fatal("validation leaked the original text", err)
		}
	}
	if *item.Order != 2 || *item.Content != "private original" {
		t.Fatal("validation modified the model answer")
	}
}
