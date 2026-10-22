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
