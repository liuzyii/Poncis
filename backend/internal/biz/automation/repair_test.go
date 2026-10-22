package automation

import (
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
		{ItemKey: "first", SourceID: new(int64(7)), Content: new(""), Order: new(int64(2)), X: new(0.9), Y: new(0.9), PositionType: new("outside")},
		{ItemKey: "new", Content: new("新しい"), Order: new(int64(1)), X: new(0.5), Y: new(0.5), PositionType: new("inside")},
	}}
	result := repairAnalysisResult(sources, raw)
	if len(result.Items) != 3 {
		t.Fatalf("repaired item count: %+v", result.Items)
	}
	if result.Items[0].SourceID != nil || deref(result.Items[0].Content) != "新しい" {
		t.Fatalf("new source placement: %+v", result.Items[0])
	}
	if result.Items[1].SourceID == nil || *result.Items[1].SourceID != 7 || deref(result.Items[1].Content) != "saved" || *result.Items[1].X != 0.1 || *result.Items[1].Y != 0.2 || *result.Items[1].PositionType != "inside" {
		t.Fatalf("captured source was not restored: %+v", result.Items[1])
	}
	if result.Items[2].SourceID == nil || *result.Items[2].SourceID != 8 || deref(result.Items[2].Content) != "補完" {
		t.Fatalf("completed source lost content or identity: %+v", result.Items[2])
	}
}

func TestRepairAnalysisFillsOmittedEntriesAndDropsInvalidNewOnes(t *testing.T) {
	sources := []editing.Source{
		{ID: 7, Raw: "", Order: 1, X: new(0.2), Y: new(0.3), PositionType: new("inside")},
		{ID: 8, Raw: "saved", Order: 2, X: new(0.4), Y: new(0.5), PositionType: new("outside")},
	}
	result := repairAnalysisResult(sources, ModelResult{Items: []Item{
		{ItemKey: "only", SourceID: new(int64(7)), Content: new(" \u3000"), Order: new(int64(2))},
		{ItemKey: "new-invalid", Content: new("no position"), Order: new(int64(3))},
	}})
	if len(result.Items) != 2 || result.Items[0].SourceID == nil || *result.Items[0].SourceID != 7 || *result.Items[0].Content != "" ||
		result.Items[1].SourceID == nil || *result.Items[1].SourceID != 8 || deref(result.Items[1].Content) != "saved" {
		t.Fatalf("omitted or blank sources were not repaired: %+v", result.Items)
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
