package automation

import (
	"errors"
	"testing"

	"poncis/backend/internal/biz/editing"
)

func TestRepairAnalysisKeepsCapturedIdentityAndOrder(t *testing.T) {
	sources := []editing.Source{
		{ID: 7, Raw: "saved", Order: 1, X: new(0.1), Y: new(0.2), PositionType: new("inside")},
		{ID: 8, Raw: "", Order: 2, X: new(0.8), Y: new(0.9), PositionType: new("outside")},
	}
	raw := ModelResult{Items: []Item{
		{ItemKey: "second", SourceID: new(int64(8)), Content: new("補完"), Order: new(int64(3)), X: new(0.8), Y: new(0.9), PositionType: new("outside")},
		{ItemKey: "first", SourceID: new(int64(7)), Content: new("recognized"), Order: new(int64(2)), X: new(0.9), Y: new(0.9), PositionType: new("outside")},
		{ItemKey: "new", Content: new("新しい"), Order: new(int64(1)), X: new(0.5), Y: new(0.5), PositionType: new("inside")},
	}}
	result, err := repairAnalysisResult(sources, raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Items) != 3 {
		t.Fatalf("repaired item count: %+v", result.Items)
	}
	if result.Items[0].SourceID != nil || deref(result.Items[0].Content) != "新しい" {
		t.Fatalf("new source placement: %+v", result.Items[0])
	}
	if result.Items[1].SourceID == nil || *result.Items[1].SourceID != 7 || deref(result.Items[1].Content) != "recognized" || *result.Items[1].X != 0.1 || *result.Items[1].Y != 0.2 || *result.Items[1].PositionType != "inside" {
		t.Fatalf("captured source was not restored: %+v", result.Items[1])
	}
	if result.Items[2].SourceID == nil || *result.Items[2].SourceID != 8 || deref(result.Items[2].Content) != "補完" {
		t.Fatalf("completed source lost content or identity: %+v", result.Items[2])
	}
}

func TestRepairAnalysisRejectsIncompleteRecognitionWithoutReplacingOrDroppingText(t *testing.T) {
	sources := []editing.Source{
		{ID: 7, Raw: "", Order: 1, X: new(0.2), Y: new(0.3), PositionType: new("inside")},
		{ID: 8, Raw: "saved", Order: 2, X: new(0.4), Y: new(0.5), PositionType: new("outside")},
	}
	for _, tc := range []struct {
		name     string
		items    []Item
		strategy string
	}{
		{"empty response", nil, "source_references"},
		{"missing saved original", []Item{analysisItem("7", 1, new(int64(7)), "recognized")}, "source_references"},
		{"blank captured original", []Item{analysisItem("7", 1, new(int64(7)), " \u3000"), analysisItem("8", 2, new(int64(8)), "recognized")}, "original_text"},
		{"blank saved original", []Item{analysisItem("7", 1, new(int64(7)), "recognized"), analysisItem("8", 2, new(int64(8)), "")}, "original_text"},
		{"discovery without position", []Item{analysisItem("7", 1, new(int64(7)), "recognized"), analysisItem("8", 2, new(int64(8)), "recognized"), {Content: new("real discovery"), Order: new(int64(3))}}, "source_positions"},
		{"unknown identity", []Item{analysisItem("7", 1, new(int64(7)), "recognized"), analysisItem("8", 2, new(int64(8)), "recognized"), analysisItem("9", 3, new(int64(9)), "unknown")}, "source_references"},
		{"duplicate identity", []Item{analysisItem("7", 1, new(int64(7)), "recognized"), analysisItem("8", 2, new(int64(8)), "recognized"), analysisItem("7 again", 3, new(int64(7)), "different text")}, "source_references"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := prepareRepairedAnalysisResult(AnalysisTask{Snapshot: AnalysisSnapshot{Sources: sources}}, ModelResult{Items: tc.items})
			var invalid *ValidationError
			if !errors.As(err, &invalid) || invalid.Strategy != tc.strategy {
				t.Fatalf("missing actionable defect: %v", err)
			}
		})
	}
}

func TestRepairTranslationDropsUnusableItemsAndKeepsUsableTranslations(t *testing.T) {
	input := Input{Sources: []SourceInput{{Source: editing.Source{ID: 7}}, {Source: editing.Source{ID: 8}}, {Source: editing.Source{ID: 9}}}}
	raw := ModelResult{Items: []Item{
		{ItemKey: "7", SourceID: new(int64(7)), Translation: "译文", Content: new("原文")},
		{ItemKey: "8", SourceID: new(int64(8)), Translation: "第一译"},
		{ItemKey: "8", SourceID: new(int64(8)), Translation: "重复"},
		{ItemKey: "9", SourceID: new(int64(9)), Translation: ""},
		{ItemKey: "x", SourceID: new(int64(10)), Translation: "未知"},
	}}
	result, stats := repairTranslationResult(input, raw)
	if len(result.Items) != 2 || result.Items[0].SourceID == nil || *result.Items[0].SourceID != 7 ||
		result.Items[0].Translation != "译文" || result.Items[0].Content != nil || result.Items[0].ItemKey != "7" ||
		result.Items[1].SourceID == nil || *result.Items[1].SourceID != 8 || result.Items[1].Translation != "第一译" {
		t.Fatalf("translation repair retained unusable items: %+v", result.Items)
	}
	if stats.DroppedBlank != 1 || stats.DroppedDuplicate != 1 || stats.DroppedUnknown != 1 || stats.StrippedFields != 1 || stats.RegeneratedKeys != 0 {
		t.Fatalf("translation repair statistics: %+v", stats)
	}
	if err := validateResult(input, result); err != nil {
		t.Fatal("repaired translation did not validate", err)
	}
}

func TestRepairProposedTermsDropsBlankDuplicatesAndInvalidFields(t *testing.T) {
	values := []ProposedTerm{
		{Source: "東京", Target: "东京", Tip: "地名", Type: 2},
		{Source: "東京", Target: "另一个译名", Tip: "重复", Type: 2},
		{Source: " ", Target: "空白", Tip: "", Type: 1},
		{Source: "京都", Target: "", Tip: "", Type: 2},
		{Source: "大阪", Target: "大阪", Tip: "地名", Type: 2},
	}
	result, stats := repairProposedTerms(values)
	if len(result) != 2 || result[0].Source != "東京" || result[1].Source != "大阪" {
		t.Fatalf("term repair kept unusable terms: %+v", result)
	}
	if stats.DroppedBlank != 2 || stats.DroppedDuplicate != 1 {
		t.Fatalf("term repair statistics: %+v", stats)
	}
}

func TestRepairCheckFindingsDropsUnsupportedAndDuplicateFindings(t *testing.T) {
	lines := []CheckLine{{SourceID: 7, Target: "天气睛朗"}}
	values := []TextCheckFinding{
		{SourceID: 7, Kind: "typo", Before: "睛", After: "晴"},
		{SourceID: 7, Kind: "typo", Before: "睛", After: "晴"},
		{SourceID: 7, Kind: "typo", Before: "不存在", After: "晴"},
		{SourceID: 8, Kind: "typo", Before: "睛", After: "晴"},
		{SourceID: 7, Kind: "other", Before: "睛", After: "晴"},
	}
	result, stats := repairCheckFindings(lines, values)
	if len(result) != 1 || result[0].Before != "睛" {
		t.Fatalf("check repair kept unsupported findings: %+v", result)
	}
	if stats.DroppedDuplicate != 1 || stats.DroppedInvalid != 2 || stats.DroppedUnknown != 1 {
		t.Fatalf("check repair statistics: %+v", stats)
	}
}

func TestRepairAndValidationUseReadingOrderRatherThanSliceOrSourceID(t *testing.T) {
	sources := []editing.Source{
		{ID: 8, Order: 2, Raw: "第二条", X: new(0.7), Y: new(0.8), PositionType: new("outside")},
		{ID: 7, Order: 1, Raw: "第一条", X: new(0.2), Y: new(0.3), PositionType: new("inside")},
	}
	result, err := repairAnalysisResult(sources, ModelResult{Items: []Item{
		analysisItem("second", 2, new(int64(8)), "第二条识别"),
		analysisItem("first", 1, new(int64(7)), "第一条识别"),
	}})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Items) != 2 || result.Items[0].SourceID == nil || *result.Items[0].SourceID != 7 ||
		result.Items[1].SourceID == nil || *result.Items[1].SourceID != 8 {
		t.Fatalf("reading order did not come from source order: %+v", result.Items)
	}
	input := PageAnalysisInput{Sources: providerSources(sources)}
	if err := input.ValidateResult(result); err != nil {
		t.Fatal("order-based result was rejected because the slice or source IDs differed", err)
	}
}

// Discoveries must retain their model-supported position in the saved chain.
// A valid coordinate does not resolve contradictory reading-order anchors.
func TestRepairAnalysisDiscoveryPlacementRequiresUnambiguousRanks(t *testing.T) {
	sources := []editing.Source{{ID: 8, Order: 2}, {ID: 7, Order: 1}}
	for _, tc := range []struct {
		name                      string
		first, second, discovered int64
		wantIndex                 int
		valid                     bool
	}{
		{"before saved chain", 20, 30, 10, 0, true},
		{"between saved anchors", 10, 30, 20, 1, true},
		{"after saved chain", 10, 20, 30, 2, true},
		{"contradictory saved anchors", 30, 10, 20, 0, false},
		{"duplicate rank", 10, 30, 10, 0, false},
		{"missing rank", 10, 30, 0, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result, err := prepareRepairedAnalysisResult(AnalysisTask{Snapshot: AnalysisSnapshot{Sources: sources}}, ModelResult{Items: []Item{
				analysisItem("second", tc.second, new(int64(8)), "second"),
				analysisItem("new", tc.discovered, nil, "discovery"),
				analysisItem("first", tc.first, new(int64(7)), "first"),
			}})
			if !tc.valid {
				var invalid *ValidationError
				if !errors.As(err, &invalid) || invalid.Strategy != "reading_order" {
					t.Fatalf("ambiguous insertion accepted: %+v %v", result, err)
				}
				return
			}
			if err != nil || len(result.Items) != 3 || result.Items[tc.wantIndex].SourceID != nil || deref(result.Items[tc.wantIndex].Content) != "discovery" {
				t.Fatalf("discovery moved: %+v %v", result, err)
			}
			for i, item := range result.Items {
				if *item.Order != int64(i+1) {
					t.Fatal("noncontiguous output", result)
				}
			}
		})
	}
	// No saved chain is valid for both a textless page and a first discovery.
	for _, items := range [][]Item{nil, {analysisItem("new", 7, nil, "first original")}} {
		if _, err := prepareRepairedAnalysisResult(AnalysisTask{}, ModelResult{Items: items}); err != nil {
			t.Fatal(err)
		}
	}
}
