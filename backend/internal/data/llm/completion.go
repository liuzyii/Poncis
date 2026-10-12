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

const maxResponseBytes = 2 * 1024 * 1024

// completionSpec keeps protocol settings with one inference capability. Content and the typed
// output remain separate, so provider transport never needs application commands or business rules.
type completionSpec struct {
	prompt       string
	version      string
	maxTokens    int
	outputSchema outputSchema
}

// completeJSON owns the shared response boundary: transport metadata survives both provider
// failures and strict output-decoding failures. Capabilities validate their required fields after it.
func (c *OpenAIClient) completeJSON(ctx context.Context, spec completionSpec, content any, output any) (automation.ModelMetadata, error) {
	answer, meta, err := c.completion(ctx, spec.prompt, content, spec.maxTokens, spec.outputSchema)
	meta.PromptVersion = spec.version
	if err != nil {
		return meta, err
	}
	return meta, decodeOutput(answer, output)
}

// completion owns the provider protocol shared by inference capabilities.
func (c *OpenAIClient) completion(ctx context.Context, prompt string, content any, maxTokens int, schema outputSchema) (string, automation.ModelMetadata, error) {
	meta := automation.ModelMetadata{Model: c.Model}
	payload := map[string]any{
		"model":        c.Model,
		"instructions": prompt,
		"input": []any{
			map[string]any{"role": "user", "content": content},
		},
		"text":              map[string]any{"format": schema},
		"reasoning":         map[string]string{"effort": "none"},
		"temperature":       0.2,
		"max_output_tokens": maxTokens,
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
			Type    string `json:"type"`
			Status  string `json:"status"`
			Role    string `json:"role"`
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"output"`
		Usage json.RawMessage `json:"usage"`
	}
	responseBody, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes+1))
	if err != nil {
		return "", meta, fmt.Errorf("read model response: %w", err)
	}
	if len(responseBody) > maxResponseBytes {
		return "", meta, fmt.Errorf("model response exceeds %d bytes", maxResponseBytes)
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
		if item.Type != "message" || item.Status != "completed" || item.Role != "assistant" || len(item.Content) != 1 || item.Content[0].Type != "output_text" || item.Content[0].Text == "" || answer != "" {
			return "", meta, errors.New("model returned unexpected output")
		}
		answer = item.Content[0].Text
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
