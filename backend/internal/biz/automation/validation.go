package automation

import (
	"fmt"
	"math"
	"strings"
	"unicode/utf8"

	"poncis/backend/internal/biz/editing"
)

const MaxModelItems = 3000

// ResultValidator checks one aspect of an answer without changing it.
// Each capability selects the strategies required by its prompt.
type ResultValidator[T any] interface{ Validate(T) error }
type ValidationRule[T any] func(T) error

func (rule ValidationRule[T]) Validate(value T) error { return rule(value) }

type ValidationRules[T any] []ResultValidator[T]

func (rules ValidationRules[T]) Validate(value T) error {
	for _, rule := range rules {
		if err := rule.Validate(value); err != nil {
			return err
		}
	}
	return nil
}

// ValidationError identifies the failed strategy and entry, never the private text.
type ValidationError struct {
	Strategy string
	ItemKey  string
	SourceID int64
	Message  string
}

func (e *ValidationError) Error() string { return e.Strategy + ": " + e.Message }
func (e *ValidationError) Unwrap() error { return ErrInvalidModelOutput }
func invalidResult(strategy, itemKey string, sourceID int64, message string) error {
	return &ValidationError{Strategy: strategy, ItemKey: itemKey, SourceID: sourceID, Message: message}
}
func invalidItem(strategy string, item Item, message string) error {
	var id int64
	if item.SourceID != nil {
		id = *item.SourceID
	}
	return invalidResult(strategy, item.ItemKey, id, message)
}
func ResultLimit[T any](limit int) ValidationRule[[]T] {
	return func(values []T) error {
		if len(values) > limit {
			return invalidResult("result_count", "", 0, fmt.Sprintf("Model returned %d entries; maximum is %d", len(values), limit))
		}
		return nil
	}
}

func validateResult(input Input, result ModelResult) error {
	return (ValidationRules[[]Item]{ResultLimit[Item](MaxModelItems), itemKeys{},
		sourceReferences{sources: modelInput(input, nil, "").Sources}, translationText{},
	}).Validate(result.Items)
}
func (input PageAnalysisInput) ValidateResult(result ModelResult) error {
	return (ValidationRules[[]Item]{ResultLimit[Item](MaxModelItems), itemKeys{},
		sourceReferences{sources: input.Sources, allowNew: true, requireAll: true},
		originalText{sources: input.Sources}, readingOrder{sources: input.Sources}, sourcePositions{sources: input.Sources},
	}).Validate(result.Items)
}

type itemKeys struct{}

func (itemKeys) Validate(items []Item) error {
	seen := make(map[string]bool, len(items))
	for _, item := range items {
		if item.ItemKey == "" || seen[item.ItemKey] {
			return invalidItem("item_keys", item, "Model returned a missing or duplicate item key")
		}
		seen[item.ItemKey] = true
	}
	return nil
}

type sourceReferences struct {
	sources    []ProviderSource
	allowNew   bool
	requireAll bool
}

func (rule sourceReferences) Validate(items []Item) error {
	known := make(map[int64]bool, len(rule.sources))
	for _, source := range rule.sources {
		known[source.ID] = true
	}
	seen := make(map[int64]bool, len(rule.sources))
	for _, item := range items {
		if item.SourceID == nil && rule.allowNew {
			continue
		}
		if item.SourceID == nil || !known[*item.SourceID] {
			return invalidItem("source_references", item, "Model returned an unknown source")
		}
		if seen[*item.SourceID] {
			return invalidItem("source_references", item, "Model returned the same source twice")
		}
		seen[*item.SourceID] = true
	}
	if rule.requireAll {
		for _, source := range rule.sources {
			if !seen[source.ID] {
				return invalidResult("source_references", "", source.ID, "Model omitted a saved source")
			}
		}
	}
	return nil
}

func validateBody(strategy string, item Item, text, field string) error {
	if strings.TrimSpace(text) == "" {
		return invalidItem(strategy, item, "Model returned missing or blank "+field)
	}
	if utf8.RuneCountInString(text) > editing.MaxBodyCharacters {
		return invalidItem(strategy, item, fmt.Sprintf("Model returned %s longer than %d characters", field, editing.MaxBodyCharacters))
	}
	return nil
}

type originalText struct{ sources []ProviderSource }

func (rule originalText) Validate(items []Item) error {
	captured := make(map[int64]string, len(rule.sources))
	for _, source := range rule.sources {
		captured[source.ID] = source.Content
	}
	for _, item := range items {
		text := deref(item.Content)
		blankAllowed := item.SourceID != nil && strings.TrimSpace(captured[*item.SourceID]) == ""
		if strings.TrimSpace(text) == "" && blankAllowed {
			if item.Translation != "" {
				return invalidItem("original_text", item, "Original extraction cannot return translations")
			}
			continue
		}
		if err := validateBody("original_text", item, text, "original text"); err != nil {
			return err
		}
		if item.Translation != "" {
			return invalidItem("original_text", item, "Original extraction cannot return translations")
		}
	}
	return nil
}

type translationText struct{}

func (translationText) Validate(items []Item) error {
	for _, item := range items {
		if err := validateBody("translation_text", item, item.Translation, "translation"); err != nil {
			return err
		}
		if item.Content != nil || item.X != nil || item.Y != nil || item.PositionType != nil || item.Order != nil {
			return invalidItem("translation_text", item, "Translation cannot return originals, coordinates or reading order")
		}
	}
	return nil
}

type readingOrder struct{ sources []ProviderSource }

func (rule readingOrder) Validate(items []Item) error {
	answered := make(map[int64]int64, len(rule.sources))
	for index, item := range items {
		if item.Order == nil || *item.Order != int64(index+1) {
			return invalidItem("reading_order", item, "Model reading order must be ascending and contiguous from 1")
		}
		if item.SourceID != nil {
			answered[*item.SourceID] = *item.Order
		}
	}
	var previous int64
	for _, source := range rule.sources {
		order := answered[source.ID]
		if order <= previous {
			return invalidResult("reading_order", "", source.ID, "Model reordered saved sources")
		}
		previous = order
	}
	return nil
}

type sourcePositions struct{ sources []ProviderSource }

func (rule sourcePositions) Validate(items []Item) error {
	known := make(map[int64]ProviderSource, len(rule.sources))
	for _, source := range rule.sources {
		known[source.ID] = source
	}
	for _, item := range items {
		if item.X == nil || item.Y == nil || item.PositionType == nil {
			return invalidItem("source_positions", item, "Model returned a marker without a position")
		}
		if math.IsNaN(*item.X) || math.IsInf(*item.X, 0) || *item.X < 0 || *item.X > 1 ||
			math.IsNaN(*item.Y) || math.IsInf(*item.Y, 0) || *item.Y < 0 || *item.Y > 1 {
			return invalidItem("source_positions", item, "Model returned a coordinate outside the page")
		}
		if *item.PositionType != "inside" && *item.PositionType != "outside" {
			return invalidItem("source_positions", item, "Model returned an invalid position type")
		}
		if item.SourceID != nil {
			source := known[*item.SourceID]
			if source.X != nil && editing.RoundSourceCoordinate(*source.X) != editing.RoundSourceCoordinate(*item.X) ||
				source.Y != nil && editing.RoundSourceCoordinate(*source.Y) != editing.RoundSourceCoordinate(*item.Y) ||
				source.PositionType != nil && *source.PositionType != *item.PositionType {
				return invalidItem("source_positions", item, "Model changed a saved source position")
			}
		}
	}
	return nil
}

func deref(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}
