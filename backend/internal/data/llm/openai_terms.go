package llm

import (
	"context"
	"encoding/json"
	"fmt"

	"poncis/backend/internal/biz/automation"
)

// ExtractTerms sends the complete saved chapter and glossary for one extraction and deduplication pass.
func (c *OpenAIClient) ExtractTerms(ctx context.Context, in automation.TermExtractionInput) ([]automation.ProposedTerm, automation.ModelMetadata, error) {
	meta := automation.ModelMetadata{Model: c.Model}
	// Keep workflow identities out of the model reference; only text and glossary facts are needed.
	type pair struct {
		Raw         string `json:"raw"`
		Translation string `json:"translation"`
		Proof       string `json:"proof"`
	}
	type term struct {
		Raw         string `json:"raw"`
		Translation string `json:"translation"`
		Tip         string `json:"tip"`
		Type        int    `json:"type"`
	}
	reference := struct {
		SourceLanguage string `json:"source_language"`
		TargetLanguage string `json:"target_language"`
		Pairs          []pair `json:"pairs"`
		Existing       struct {
			Terms []term `json:"terms"`
		} `json:"existing"`
		ContextTerms []term `json:"context_terms"`
	}{SourceLanguage: in.SourceLanguage, TargetLanguage: in.TargetLanguage, Pairs: make([]pair, 0, len(in.Pairs))}
	reference.Existing.Terms = make([]term, 0, len(in.Existing.Terms))
	reference.ContextTerms = make([]term, 0, len(in.ContextTerms))
	for _, entry := range in.Pairs {
		reference.Pairs = append(reference.Pairs, pair{Raw: entry.Source, Translation: entry.Target, Proof: entry.Proof})
	}
	for _, value := range in.Existing.Terms {
		reference.Existing.Terms = append(reference.Existing.Terms, term{Raw: value.Source, Translation: value.Target, Tip: value.Tip, Type: value.Type})
	}
	for _, value := range in.ContextTerms {
		reference.ContextTerms = append(reference.ContextTerms, term{Raw: value.Source, Translation: value.Target, Tip: value.Tip, Type: value.Type})
	}
	input, err := json.Marshal(reference)
	if err != nil {
		return nil, meta, err
	}
	var result struct {
		Terms *[]struct {
			Raw         string `json:"raw"`
			Translation string `json:"translation"`
			Tip         string `json:"tip"`
			Type        int    `json:"type"`
		} `json:"terms"`
	}
	meta, err = c.completeJSON(ctx, completionSpec{service: termsService, outputSchema: termOutputSchema()}, string(input), &result)
	if err != nil {
		return nil, meta, err
	}
	if result.Terms == nil {
		return nil, meta, fmt.Errorf("%w: terms array required", automation.ErrInvalidModelOutput)
	}
	terms := make([]automation.ProposedTerm, 0, len(*result.Terms))
	for _, value := range *result.Terms {
		terms = append(terms, automation.ProposedTerm{Source: value.Raw, Target: value.Translation, Tip: value.Tip, Type: value.Type})
	}
	return terms, meta, nil
}
