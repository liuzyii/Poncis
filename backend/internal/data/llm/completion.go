package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"poncis/backend/internal/biz/automation"
)

// completionSpec keeps protocol settings with one inference capability. Content and the typed
// output remain separate, so provider transport never needs application commands or business rules.
type completionSpec struct {
	prompt       string
	version      string
	outputSchema outputSchema
}

// completeJSON owns the shared response boundary: transport metadata survives both provider
// failures and strict output-decoding failures. Capabilities validate their required fields after it.
func (c *OpenAIClient) completeJSON(ctx context.Context, spec completionSpec, content any, output any) (automation.ModelMetadata, error) {
	answer, meta, err := c.completion(ctx, spec, content)
	meta.PromptVersion = spec.version
	if err != nil {
		return meta, err
	}
	if err := decodeOutput(answer, output); err != nil {
		return meta, fmt.Errorf("%w: %w", automation.ErrInvalidModelOutput, err)
	}
	return meta, nil
}

// completion owns the provider protocol shared by inference capabilities.
func (c *OpenAIClient) completion(ctx context.Context, spec completionSpec, content any) (string, automation.ModelMetadata, error) {
	meta := automation.ModelMetadata{Model: c.Model}
	payload := map[string]any{
		"model":        c.Model,
		"instructions": spec.prompt,
		"input": []any{
			map[string]any{"role": "user", "content": content},
		},
		"text":      map[string]any{"format": spec.outputSchema},
		"reasoning": map[string]string{"effort": c.ReasoningEffort},
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", meta, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/responses", bytes.NewReader(raw))
	if err != nil {
		return "", meta, err
	}
	req.Header.Set("Authorization", "Bearer "+c.Key)
	req.Header.Set("Content-Type", "application/json")
	response, err := c.HTTP.Do(req)
	if err != nil {
		return "", meta, fmt.Errorf("model transport failed: %w", err)
	}
	defer response.Body.Close()
	meta.RequestID = response.Header.Get("X-Request-Id")
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return "", meta, fmt.Errorf("model returned HTTP %d", response.StatusCode)
	}
	var envelope struct {
		Status string `json:"status"`
		Output []struct {
			Type    string          `json:"type"`
			Status  string          `json:"status"`
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"output"`
		Usage json.RawMessage `json:"usage"`
	}
	responseBody, err := io.ReadAll(response.Body)
	if err != nil {
		return "", meta, fmt.Errorf("read model response: %w", err)
	}
	if err := json.Unmarshal(responseBody, &envelope); err != nil {
		return "", meta, fmt.Errorf("invalid model response: %w", err)
	}
	meta.Usage = envelope.Usage
	if envelope.Status != "completed" {
		return "", meta, errors.New("model response was not completed")
	}
	var answer string
	for _, item := range envelope.Output {
		if item.Type == "reasoning" {
			continue
		}
		if item.Type != "message" || item.Status != "completed" || item.Role != "assistant" || answer != "" {
			return "", meta, errors.New("model returned unexpected output")
		}
		var final []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if err := json.Unmarshal(item.Content, &final); err != nil || len(final) != 1 || final[0].Type != "output_text" || final[0].Text == "" {
			return "", meta, errors.New("model returned unexpected output")
		}
		answer = final[0].Text
	}
	if answer == "" {
		return "", meta, errors.New("model returned no text")
	}
	return answer, meta, nil
}

// decodeOutput applies the same strict JSON contract to every inference capability.
// Required fields and business validation remain with the capability and its use case.
func decodeOutput(answer string, output any) error {
	decoder := json.NewDecoder(strings.NewReader(answer))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(output); err != nil {
		return fmt.Errorf("invalid model output schema: %w", err)
	}
	var trailing any
	if decoder.Decode(&trailing) != io.EOF {
		return errors.New("model output has trailing data")
	}
	return nil
}
