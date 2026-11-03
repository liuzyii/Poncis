package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"syscall"

	"poncis/backend/internal/biz/automation"
)

// completionSpec keeps protocol settings with one inference capability. Content and the typed
// output remain separate, so provider transport never needs application commands or business rules.
type completionSpec struct {
	service      taskService
	outputSchema outputSchema
}

// completeJSON owns the shared response boundary: transport metadata survives both provider
// failures and strict output-decoding failures. Capabilities validate their required fields after it.
func (c *OpenAIClient) completeJSON(ctx context.Context, spec completionSpec, content any, output any) (automation.ModelMetadata, error) {
	answer, meta, err := c.completion(ctx, spec, content)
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
	config, err := readTaskConfig(c.AutomationConfigDir, spec.service)
	if err != nil {
		return "", meta, err
	}
	if config.Model != "" {
		meta.Model = config.Model
	}
	meta.PromptVersion = config.Version
	payload := map[string]any{
		"model":        meta.Model,
		"instructions": config.Prompt,
		"input": []any{
			map[string]any{"role": "user", "content": content},
		},
		"text":      map[string]any{"format": spec.outputSchema},
		"reasoning": map[string]string{"effort": config.ReasoningEffort},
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
	meta.Attempts = 1
	response, err := c.HTTP.Do(req)
	if err != nil {
		return "", meta, classifyTransportFailure(ctx, "model transport failed", err)
	}
	defer response.Body.Close()
	meta.RequestID = response.Header.Get("X-Request-Id")
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		cause := fmt.Errorf("model returned HTTP %d", response.StatusCode)
		switch response.StatusCode {
		case http.StatusRequestTimeout, http.StatusTooManyRequests, http.StatusInternalServerError,
			http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
			return "", meta, &automation.RetryableModelError{Cause: cause}
		default:
			return "", meta, cause
		}
	}
	var envelope struct {
		ID     any    `json:"id"`
		Status string `json:"status"`
		Output []struct {
			Type    string          `json:"type"`
			Status  string          `json:"status"`
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"output"`
		Usage             json.RawMessage `json:"usage"`
		IncompleteDetails struct {
			Reason string `json:"reason"`
		} `json:"incomplete_details"`
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	responseBody, err := io.ReadAll(response.Body)
	if err != nil {
		return "", meta, classifyTransportFailure(ctx, "read model response", err)
	}
	if err := json.Unmarshal(responseBody, &envelope); err != nil {
		return "", meta, automation.ModelOutputEnvelope
	}
	if meta.RequestID == "" {
		meta.RequestID, _ = envelope.ID.(string)
	}
	meta.Usage = envelope.Usage
	if envelope.Status != "completed" {
		cause := errors.New("model response was not completed")
		if envelope.IncompleteDetails.Reason == "content_filter" {
			return "", meta, cause
		}
		if envelope.Error.Code == "server_error" || envelope.Error.Code == "rate_limit_exceeded" {
			return "", meta, &automation.RetryableModelError{Cause: cause}
		}
		if envelope.Status == "incomplete" {
			return "", meta, automation.ModelOutputIncomplete
		}
		return "", meta, cause
	}
	var answer string
	for _, item := range envelope.Output {
		if item.Type == "reasoning" {
			continue
		}
		if item.Type != "message" || item.Status != "completed" || item.Role != "assistant" || answer != "" {
			return "", meta, automation.ModelOutputMessage
		}
		var final []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if err := json.Unmarshal(item.Content, &final); err != nil {
			return "", meta, automation.ModelOutputMessage
		}
		for _, part := range final {
			if part.Type == "refusal" {
				return "", meta, errors.New("model returned unexpected output: refusal")
			}
		}
		if len(final) != 1 || final[0].Type != "output_text" || final[0].Text == "" {
			return "", meta, automation.ModelOutputMessage
		}
		answer = final[0].Text
	}
	if answer == "" {
		return "", meta, automation.ModelOutputEmpty
	}
	return answer, meta, nil
}

func classifyTransportFailure(ctx context.Context, phase string, cause error) error {
	err := fmt.Errorf("%s: %w", phase, cause)
	if ctx.Err() != nil || errors.Is(cause, context.Canceled) || errors.Is(cause, context.DeadlineExceeded) {
		return err
	}
	var network net.Error
	if (errors.As(cause, &network) && (network.Timeout() || network.Temporary())) ||
		errors.Is(cause, io.EOF) || errors.Is(cause, io.ErrUnexpectedEOF) ||
		errors.Is(cause, syscall.ECONNRESET) || errors.Is(cause, syscall.ECONNREFUSED) || errors.Is(cause, syscall.EPIPE) {
		return &automation.RetryableModelError{Cause: err}
	}
	return err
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

func classifyOutputDecodeError(err error) error {
	var syntax *json.SyntaxError
	var fieldType *json.UnmarshalTypeError
	switch {
	case errors.As(err, &syntax), errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return automation.ModelOutputJSONSyntax
	case errors.As(err, &fieldType):
		return automation.ModelOutputJSONType
	case strings.Contains(err.Error(), "unknown field"):
		return automation.ModelOutputUnknownField
	case strings.Contains(err.Error(), "trailing data"):
		return automation.ModelOutputTrailingData
	default:
		return automation.ErrInvalidModelOutput
	}
}
