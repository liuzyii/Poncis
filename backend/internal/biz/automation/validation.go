package automation

import (
	"math"
	"strings"
	"unicode/utf8"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/editing"
)

const maxItems = 3000

// A reviewed answer may edit or omit offered rows, but never introduce a different source binding.
func validateReviewedResult(original *ModelResult, reviewed ModelResult) error {
	if original == nil {
		return &biz.Error{Code: biz.CodeConflict, Message: "Task has no offered result"}
	}
	known := make(map[string]*int64, len(original.Items))
	for _, item := range original.Items {
		known[item.ItemKey] = item.SourceID
	}
	for _, item := range reviewed.Items {
		sourceID, found := known[item.ItemKey]
		if !found || (sourceID == nil) != (item.SourceID == nil) || (sourceID != nil && *sourceID != *item.SourceID) {
			return &biz.Error{Code: biz.CodeInvalid, Message: "Reviewed result changed an offered source binding"}
		}
	}
	return nil
}

// validateResult keeps only a structurally usable translation answer. A discovered page answers with
// new lines only; a captured page answers its own known lines, each one at most once.
func validateResult(input Input, result ModelResult) error {
	return validateTranslationResult(input, result, false)
}

// Reviewed content may intentionally clear a translation; generated content must be nonblank.
func validateTranslationResult(input Input, result ModelResult, reviewed bool) error {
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
		if !reviewed && strings.TrimSpace(item.Translation) == "" {
			return &biz.Error{Code: biz.CodeInvalid, Message: "Model returned a blank translation"}
		}
		if utf8.RuneCountInString(item.Translation) > editing.MaxBodyCharacters {
			return &biz.Error{Code: biz.CodeInvalid, Message: "Model returned an oversized translation"}
		}
		if input.InitialPage {
			// A discovered line is new text: it carries no identifier, and it needs a real position.
			if item.SourceID != nil || strings.TrimSpace(deref(item.Content)) == "" {
				return &biz.Error{Code: biz.CodeInvalid, Message: "Model returned an unknown source"}
			}
			if utf8.RuneCountInString(*item.Content) > editing.MaxBodyCharacters {
				return &biz.Error{Code: biz.CodeInvalid, Message: "Model returned oversized original text"}
			}
			if err := item.validateMarker(true); err != nil {
				return err
			}
			continue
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

// validateAnalysisResult keeps only a structurally usable recognition answer.
func validateAnalysisResult(snapshot AnalysisSnapshot, result ModelResult) error {
	if len(result.Items) > maxItems {
		return &biz.Error{Code: biz.CodeInvalid, Message: "Model returned too many items"}
	}
	known := map[int64]bool{}
	for _, source := range snapshot.Sources {
		known[source.ID] = true
	}
	keys := map[string]bool{}
	sources := map[int64]bool{}
	for _, item := range result.Items {
		if item.ItemKey == "" || keys[item.ItemKey] {
			return &biz.Error{Code: biz.CodeInvalid, Message: "Model returned an invalid item key"}
		}
		keys[item.ItemKey] = true
		if item.SourceID != nil && !known[*item.SourceID] {
			return &biz.Error{Code: biz.CodeInvalid, Message: "Model returned an unknown source"}
		}
		if item.SourceID == nil && !snapshot.InitialPage {
			return &biz.Error{Code: biz.CodeInvalid, Message: "Model returned an unknown source"}
		}
		if item.SourceID != nil {
			if sources[*item.SourceID] {
				return &biz.Error{Code: biz.CodeInvalid, Message: "Model returned the same source twice"}
			}
			sources[*item.SourceID] = true
		}
		if (snapshot.InitialPage || item.Content != nil) && strings.TrimSpace(deref(item.Content)) == "" {
			return &biz.Error{Code: biz.CodeInvalid, Message: "Model returned blank original text"}
		}
		if item.Content != nil && utf8.RuneCountInString(*item.Content) > editing.MaxBodyCharacters {
			return &biz.Error{Code: biz.CodeInvalid, Message: "Model returned oversized original text"}
		}
		if err := item.validateMarker(snapshot.InitialPage); err != nil {
			return err
		}
	}
	return nil
}

// validateMarker distinguishes a discovered bubble's required marker from optional recognition fields.
func (item Item) validateMarker(required bool) error {
	if required && (item.X == nil || item.Y == nil || item.PositionType == nil) {
		return &biz.Error{Code: biz.CodeInvalid, Message: "Model returned a marker without a position"}
	}
	if (item.X == nil) != (item.Y == nil) {
		return &biz.Error{Code: biz.CodeInvalid, Message: "Model returned half a marker"}
	}
	if item.X != nil && (math.IsNaN(*item.X) || math.IsInf(*item.X, 0) || *item.X < 0 || *item.X > 1 ||
		math.IsNaN(*item.Y) || math.IsInf(*item.Y, 0) || *item.Y < 0 || *item.Y > 1) {
		return &biz.Error{Code: biz.CodeInvalid, Message: "Model returned a coordinate outside the page"}
	}
	if item.PositionType != nil && *item.PositionType != "inside" && *item.PositionType != "outside" {
		return &biz.Error{Code: biz.CodeInvalid, Message: "Model returned an invalid position type"}
	}
	return nil
}

func deref(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}
