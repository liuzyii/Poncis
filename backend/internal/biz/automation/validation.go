package automation

import (
	"math"
	"strings"
	"unicode/utf8"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/editing"
)

const maxItems = 3000

// validateResult keeps only a structurally usable translation answer for saved originals: each
// supplied source is answered at most once, and new lines are never created here.
func validateResult(input Input, result ModelResult) error {
	if len(result.Items) > maxItems {
		return &biz.Error{Code: biz.CodeInvalid, Message: "Model returned too many items"}
	}
	known := map[int64]bool{}
	for _, entry := range input.Sources {
		known[entry.Source.ID] = true
	}
	keys := map[string]bool{}
	answered := map[int64]bool{}
	for _, item := range result.Items {
		if item.ItemKey == "" || keys[item.ItemKey] {
			return &biz.Error{Code: biz.CodeInvalid, Message: "Model returned an invalid item key"}
		}
		keys[item.ItemKey] = true
		if strings.TrimSpace(item.Translation) == "" {
			return &biz.Error{Code: biz.CodeInvalid, Message: "Model returned a blank translation"}
		}
		if utf8.RuneCountInString(item.Translation) > editing.MaxBodyCharacters {
			return &biz.Error{Code: biz.CodeInvalid, Message: "Model returned an oversized translation"}
		}
		if item.SourceID == nil || !known[*item.SourceID] {
			return &biz.Error{Code: biz.CodeInvalid, Message: "Model returned an unknown source"}
		}
		if answered[*item.SourceID] {
			return &biz.Error{Code: biz.CodeInvalid, Message: "Model returned the same source twice"}
		}
		answered[*item.SourceID] = true
	}
	return nil
}

// validateAnalysisResult requires one complete original-and-position answer per saved source while
// preserving their supplied positions and relative order while inserting discovered originals.
// A source-less page may legitimately contain no text.
func validateAnalysisResult(snapshot AnalysisSnapshot, result ModelResult) error {
	if len(result.Items) > maxItems {
		return &biz.Error{Code: biz.CodeInvalid, Message: "Model returned too many items"}
	}
	known := make(map[int64]int, len(snapshot.Sources))
	for i, source := range snapshot.Sources {
		known[source.ID] = i + 1
	}
	keys := make(map[string]bool, len(result.Items))
	answered := make(map[int64]int64, len(known))
	orders := make(map[int64]bool, len(result.Items))
	for _, item := range result.Items {
		if item.ItemKey == "" || keys[item.ItemKey] {
			return &biz.Error{Code: biz.CodeInvalid, Message: "Model returned an invalid item key"}
		}
		keys[item.ItemKey] = true
		if item.Order == nil || *item.Order < 1 || *item.Order > int64(len(result.Items)) || orders[*item.Order] {
			return &biz.Error{Code: biz.CodeInvalid, Message: "Model returned an invalid reading order"}
		}
		orders[*item.Order] = true
		if item.SourceID != nil {
			if known[*item.SourceID] == 0 {
				return &biz.Error{Code: biz.CodeInvalid, Message: "Model returned an unknown source"}
			}
			if answered[*item.SourceID] != 0 {
				return &biz.Error{Code: biz.CodeInvalid, Message: "Model returned the same source twice"}
			}
			answered[*item.SourceID] = *item.Order
		}
		if item.Content == nil || strings.TrimSpace(*item.Content) == "" {
			return &biz.Error{Code: biz.CodeInvalid, Message: "Model returned missing or blank original text"}
		}
		if utf8.RuneCountInString(*item.Content) > editing.MaxBodyCharacters {
			return &biz.Error{Code: biz.CodeInvalid, Message: "Model returned oversized original text"}
		}
		if item.Translation != "" {
			return &biz.Error{Code: biz.CodeInvalid, Message: "Original extraction cannot return translations"}
		}
		if item.X == nil || item.Y == nil || item.PositionType == nil {
			return &biz.Error{Code: biz.CodeInvalid, Message: "Model returned a marker without a position"}
		}
		if math.IsNaN(*item.X) || math.IsInf(*item.X, 0) || *item.X < 0 || *item.X > 1 ||
			math.IsNaN(*item.Y) || math.IsInf(*item.Y, 0) || *item.Y < 0 || *item.Y > 1 {
			return &biz.Error{Code: biz.CodeInvalid, Message: "Model returned a coordinate outside the page"}
		}
		if *item.PositionType != "inside" && *item.PositionType != "outside" {
			return &biz.Error{Code: biz.CodeInvalid, Message: "Model returned an invalid position type"}
		}
		if item.SourceID != nil {
			order := known[*item.SourceID]
			source := snapshot.Sources[order-1]
			if source.X != nil && editing.RoundSourceCoordinate(*source.X) != editing.RoundSourceCoordinate(*item.X) ||
				source.Y != nil && editing.RoundSourceCoordinate(*source.Y) != editing.RoundSourceCoordinate(*item.Y) ||
				source.PositionType != nil && *source.PositionType != *item.PositionType {
				return &biz.Error{Code: biz.CodeInvalid, Message: "Model changed a saved source position"}
			}
		}
	}
	if len(answered) != len(known) {
		return &biz.Error{Code: biz.CodeInvalid, Message: "Model omitted a saved source"}
	}
	var previous int64
	for _, source := range snapshot.Sources {
		order := answered[source.ID]
		if order <= previous {
			return &biz.Error{Code: biz.CodeInvalid, Message: "Model reordered saved sources"}
		}
		previous = order
	}
	return nil
}

func deref(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}
