package llm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"poncis/backend/internal/biz/automation"
)

func providerEnvelope(status, content string) map[string]any {
	return map[string]any{"status": status, "output": []any{map[string]any{"type": "message", "status": "completed", "role": "assistant", "content": []any{map[string]string{"type": "output_text", "text": content}}}}, "usage": map[string]int{"total_tokens": 12}}
}

// All inference capabilities must retain their paid-response metadata even when the answer
// violates their output contract. This also exercises the common boundary without a live provider.
func TestInferenceCapabilitiesRetainMetadataAfterInvalidOutput(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("X-Request-Id", "invalid-output-receipt")
		_ = json.NewEncoder(w).Encode(providerEnvelope("completed", `{"unexpected":true}`))
	}))
	defer server.Close()
	client, err := NewClient(Config{LLMBaseURL: server.URL, LLMKey: "isolated", LLMModel: "isolated-model"})
	if err != nil {
		t.Fatal(err)
	}
	for _, capability := range []struct {
		name, version string
		call          func() (automation.ModelMetadata, error)
	}{
		{"recognition", "source-analysis-v5", func() (automation.ModelMetadata, error) {
			_, meta, err := client.AnalyzePage(context.Background(), automation.PageAnalysisInput{Mode: "text"})
			return meta, err
		}},
		{"translation", "prefill-v8", func() (automation.ModelMetadata, error) {
			_, meta, err := client.GenerateTranslations(context.Background(), automation.TranslationInput{})
			return meta, err
		}},
		{"terminology", "term-extraction-v2", func() (automation.ModelMetadata, error) {
			_, meta, err := client.ExtractTerms(context.Background(), automation.TermExtractionInput{})
			return meta, err
		}},
		{"text check", "text-check-v6", func() (automation.ModelMetadata, error) {
			_, meta, err := client.CheckText(context.Background(), automation.TextCheckInput{})
			return meta, err
		}},
	} {
		t.Run(capability.name, func(t *testing.T) {
			meta, err := capability.call()
			if err == nil || !strings.Contains(err.Error(), "invalid model output schema") {
				t.Fatal("capability accepted an answer outside its schema", err)
			}
			if meta.Model != "isolated-model" || meta.PromptVersion != capability.version || meta.RequestID != "invalid-output-receipt" || string(meta.Usage) != `{"total_tokens":12}` {
				t.Fatal("invalid answer lost its paid-response metadata", meta)
			}
		})
	}
	if calls.Load() != 4 {
		t.Fatal("invalid output triggered an implicit provider retry", calls.Load())
	}
}

func TestCompletionRejectsOversizedOrTrailingEnvelope(t *testing.T) {
	raw, _ := json.Marshal(providerEnvelope("completed", "{}"))
	valid := string(raw)
	for _, tc := range []struct {
		name      string
		body      string
		wantError string
	}{
		{"valid", valid, ""},
		{"oversized padding", valid + strings.Repeat(" ", maxResponseBytes), "exceeds"},
		{"second JSON value", valid + `{}`, "invalid model response"},
		{"incomplete", `{"status":"incomplete","output":[]}`, "not completed"},
		{"failed", `{"status":"failed","output":[]}`, "not completed"},
		{"no output", `{"status":"completed","output":[]}`, "no text"},
		{"refusal", `{"status":"completed","output":[{"type":"message","role":"assistant","status":"completed","content":[{"type":"refusal"}]}]}`, "unexpected output"},
		{"partial message", `{"status":"completed","output":[{"type":"message","role":"assistant","status":"incomplete","content":[{"type":"output_text","text":"{}"}]}]}`, "unexpected output"},
		{"multiple answers", `{"status":"completed","output":[{"type":"message","role":"assistant","status":"completed","content":[{"type":"output_text","text":"{}"}]},{"type":"message","role":"assistant","status":"completed","content":[{"type":"output_text","text":"{}"}]}]}`, "unexpected output"},
		{"tool call", `{"status":"completed","output":[{"type":"function_call","name":"save"}]}`, "unexpected output"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("X-Request-Id", "envelope-check")
				_, _ = w.Write([]byte(tc.body))
			}))
			defer server.Close()
			client, err := NewClient(Config{LLMBaseURL: server.URL, LLMKey: "isolated", LLMModel: "isolated"})
			if err != nil {
				t.Fatal(err)
			}
			content, meta, err := client.completion(context.Background(), "prompt", "data", 16000, checkOutputSchema())
			if tc.wantError == "" {
				if err != nil || content != "{}" {
					t.Fatalf("valid completion: %q, %v", content, err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.wantError) {
				t.Fatalf("want %q error, got %v", tc.wantError, err)
			}
			if meta.RequestID != "envelope-check" {
				t.Fatal("error lost provider request metadata")
			}
		})
	}
}
