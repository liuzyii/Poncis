package automation

import (
	"slices"
	"unicode/utf8"

	"poncis/backend/internal/biz/editing"
)

const contextTextBudget = 64 * 1024
const glossaryTextBudget = 32 * 1024

// Source limits also bound repository reads; one extra source detects a truncated page.
const (
	ContextPageSourceLimit     = 3000
	ContextAdjacentSourceLimit = 200
	contextSourceTextLimit     = 8192
	contextTranslationLimit    = 16384
)

// Bounded returns a reference line within the context's byte limits, preserving UTF-8 text.
func (line ContextLine) Bounded() ContextLine {
	content, contentCut := contextText(line.Content, contextSourceTextLimit)
	translation, translationCut := contextText(line.Translation, contextTranslationLimit)
	line.Content, line.Translation = content, translation
	line.Truncated = line.Truncated || contentCut || translationCut
	return line
}

// boundContext keeps the frozen reference inside its budget, trimming project prose first, then the
// current page, then the adjacent pages, and reporting every trim it had to make.
func boundContext(value TranslationContext) TranslationContext {
	remaining := contextTextBudget
	take := func(text *string, limit int) bool {
		limit = min(limit, remaining)
		out, truncated := contextText(*text, limit)
		*text = out
		remaining -= len(out)
		value.Truncated = value.Truncated || truncated
		return truncated
	}
	take(&value.Project.Name, 1000)
	take(&value.Project.Description, 12000)
	boundPage := func(page *PageContext, limit int) {
		if len(page.Sources) > limit {
			page.Sources = page.Sources[:limit]
			page.Truncated = true
		}
		page.Sources = slices.Clone(page.Sources)
		if take(&page.Path, 2000) {
			page.Truncated = true
		}
		kept := page.Sources[:0]
		for _, line := range page.Sources {
			if remaining == 0 {
				page.Truncated = true
				break
			}
			line = line.Bounded()
			line.Truncated = take(&line.Content, remaining) || line.Truncated
			line.Truncated = take(&line.Translation, remaining) || line.Truncated
			line.X, line.Y = editing.RoundSourceCoordinatePointer(line.X), editing.RoundSourceCoordinatePointer(line.Y)
			page.Truncated = page.Truncated || line.Truncated
			kept = append(kept, line)
		}
		page.Sources = kept
		value.Truncated = value.Truncated || page.Truncated
	}
	boundPage(&value.CurrentPage, ContextPageSourceLimit)
	value.AdjacentPages = slices.Clone(value.AdjacentPages)
	for i := range value.AdjacentPages {
		boundPage(&value.AdjacentPages[i], ContextAdjacentSourceLimit)
	}
	return value
}

// contextText truncates one text on a rune boundary and reports whether it had to.
func contextText(text string, limit int) (string, bool) {
	if limit < 0 {
		limit = 0
	}
	if len(text) <= limit {
		return text, false
	}
	for limit > 0 && !utf8.RuneStart(text[limit]) {
		limit--
	}
	return text[:limit], true
}

// boundTerms keeps the glossary inside its own byte budget and its entry cap.
func boundTerms(values []TermReference) ([]TermReference, bool) {
	remaining := glossaryTextBudget
	kept := make([]TermReference, 0, min(len(values), 500))
	truncated := len(values) > 500
	for _, term := range values[:min(len(values), 500)] {
		size := len(term.Source) + len(term.Target) + len(term.Tip)
		if size > remaining {
			truncated = true
			continue
		}
		kept = append(kept, term)
		remaining -= size
	}
	return kept, truncated
}

// modelInput adapts one admitted task to what the model client consumes; the provider sees the thin
// source references, never the editing rows.
func modelInput(input Input, image []byte, contentType string) TranslationInput {
	in := TranslationInput{
		Image:          image,
		ContentType:    contentType,
		SourceLanguage: input.SourceLanguage,
		TargetLanguage: input.TargetLanguage,
		Terms:          input.Terms,
		Context:        input.Context,
		Sources:        make([]ProviderSource, len(input.Sources)),
	}
	for i, source := range input.Sources {
		in.Sources[i] = providerSource(source.Source)
	}
	return in
}

func providerSources(sources []editing.Source) []ProviderSource {
	sources = editingSourcesInReadingOrder(sources)
	values := make([]ProviderSource, len(sources))
	for i, source := range sources {
		values[i] = providerSource(source)
	}
	return values
}

func providerSource(source editing.Source) ProviderSource {
	return ProviderSource{
		ID: source.ID, Content: source.Raw, Order: source.Order,
		X: editing.RoundSourceCoordinatePointer(source.X), Y: editing.RoundSourceCoordinatePointer(source.Y), PositionType: source.PositionType,
	}
}
