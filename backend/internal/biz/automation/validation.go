package automation

import (
	"fmt"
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
	sources []ProviderSource
}

func (rule sourceReferences) Validate(items []Item) error {
	known := make(map[int64]bool, len(rule.sources))
	for _, source := range rule.sources {
		known[source.ID] = true
	}
	seen := make(map[int64]bool, len(rule.sources))
	for _, item := range items {
		if item.SourceID == nil || !known[*item.SourceID] {
			return invalidItem("source_references", item, "Model returned an unknown source")
		}
		if seen[*item.SourceID] {
			return invalidItem("source_references", item, "Model returned the same source twice")
		}
		seen[*item.SourceID] = true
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
