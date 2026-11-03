package automation

import (
	"testing"

	"poncis/backend/internal/biz/editing"
)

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
	lines := []CheckLine{{Field: CheckTranslation, SourceID: 7, Target: "天气睛朗"}}
	values := []TextCheckFinding{
		{SourceID: 7, Field: CheckTranslation, Kind: "typo", Before: "睛", After: "晴"},
		{SourceID: 7, Field: CheckTranslation, Kind: "typo", Before: "睛", After: "晴"},
		{SourceID: 7, Field: CheckTranslation, Kind: "typo", Before: "不存在", After: "晴"},
		{SourceID: 8, Field: CheckTranslation, Kind: "typo", Before: "睛", After: "晴"},
		{SourceID: 7, Field: CheckTranslation, Kind: "other", Before: "睛", After: "晴"},
	}
	result, stats := repairCheckFindings(lines, values)
	if len(result) != 1 || result[0].Before != "睛" {
		t.Fatalf("check repair kept unsupported findings: %+v", result)
	}
	if stats.DroppedDuplicate != 1 || stats.DroppedInvalid != 2 || stats.DroppedUnknown != 1 {
		t.Fatalf("check repair statistics: %+v", stats)
	}
}
