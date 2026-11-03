package llm

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"

	"poncis/backend/internal/biz/automation"
)

func (c *OpenAIClient) CheckText(ctx context.Context, in automation.TextCheckInput) ([]automation.TextCheckFinding, automation.ModelMetadata, error) {
	meta := automation.ModelMetadata{Model: c.Model}
	type line struct {
		SourceID string `json:"source_id"`
		Field    string `json:"field"`
		Source   string `json:"source"`
		Target   string `json:"target"`
	}
	reference := struct {
		SourceLanguage string                     `json:"source_language"`
		TargetLanguage string                     `json:"target_language"`
		Lines          []line                     `json:"lines"`
		Terms          []automation.TermReference `json:"terms"`
	}{SourceLanguage: in.SourceLanguage, TargetLanguage: in.TargetLanguage, Lines: make([]line, len(in.Lines)), Terms: append([]automation.TermReference{}, in.Terms...)}
	for i, value := range in.Lines {
		reference.Lines[i] = line{strconv.FormatInt(value.SourceID, 10), value.Field, value.Source, value.Target}
	}
	raw, err := json.Marshal(reference)
	if err != nil {
		return nil, meta, err
	}
	if len(raw) > automation.MaxReferenceBytes {
		return nil, meta, errors.New("text check reference is too large")
	}
	type finding struct {
		SourceID int64  `json:"source_id,string"`
		Field    string `json:"field"`
		Kind     string `json:"kind"`
		Before   string `json:"before"`
		After    string `json:"after"`
		Reason   string `json:"reason"`
	}
	var wire struct {
		Findings *[]finding `json:"findings"`
	}
	meta, err = c.completeJSON(ctx, completionSpec{service: checkService, outputSchema: checkOutputSchema(in.Lines)}, string(raw), &wire)
	if err != nil {
		return nil, meta, err
	}
	if wire.Findings == nil {
		return nil, meta, errors.New("model output requires a findings array")
	}
	values := make([]automation.TextCheckFinding, len(*wire.Findings))
	for i, value := range *wire.Findings {
		values[i] = automation.TextCheckFinding{SourceID: value.SourceID, Field: value.Field, Kind: value.Kind, Before: value.Before, After: value.After, Reason: value.Reason}
	}
	return values, meta, nil
}
