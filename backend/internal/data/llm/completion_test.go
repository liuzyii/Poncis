package llm

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestLLMConnectTimeoutDoesNotLimitResponseGeneration(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]json.RawMessage
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Error("shared transport request is not JSON", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if _, exists := payload["max_output_tokens"]; exists {
			t.Error("shared transport must omit the application output-token budget")
		}
		if _, exists := payload["temperature"]; exists {
			t.Error("shared transport must use the provider's default temperature")
		}
		var reasoning struct {
			Effort string `json:"effort"`
		}
		if err := json.Unmarshal(payload["reasoning"], &reasoning); err != nil || reasoning.Effort != "low" {
			t.Error("shared transport changed configured low reasoning", reasoning, err)
		}
		time.Sleep(100 * time.Millisecond)
		_ = json.NewEncoder(w).Encode(providerEnvelope("completed", `{}`))
	}))
	defer server.Close()
	client, err := NewClient(Config{AutomationConfigDir: testTaskConfigs(t, "low"), LLMBaseURL: server.URL, LLMKey: "isolated", LLMModel: "isolated", ConnectTimeout: 30 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer client.HTTP.CloseIdleConnections()
	transport := client.HTTP.Transport.(*http.Transport)
	if client.HTTP.Timeout != 0 || transport.ResponseHeaderTimeout != 0 || transport.TLSHandshakeTimeout != 30*time.Millisecond {
		t.Fatal("connection configuration became a response or transfer deadline")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if _, _, err := client.completion(ctx, completionSpec{service: checkService, outputSchema: checkOutputSchema(nil)}, "data"); err != nil {
		t.Fatal("response generation was limited by the connection timeout", err)
	}
}

func TestLLMConfiguredTimeoutBoundsTLSSetup(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	release := make(chan struct{})
	defer close(release)
	go func() {
		conn, err := listener.Accept()
		if err == nil {
			defer conn.Close()
			<-release
		}
	}()
	client, err := NewClient(Config{AutomationConfigDir: testTaskConfigDir, LLMBaseURL: "https://" + listener.Addr().String(), LLMKey: "isolated", LLMModel: "isolated", ConnectTimeout: 30 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer client.HTTP.CloseIdleConnections()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, client.BaseURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.HTTP.Do(request); err == nil || !strings.Contains(err.Error(), "TLS handshake timeout") {
		t.Fatal("TLS setup did not use the configured connection timeout", err)
	}
}

func TestLLMRejectsInvalidConnectionTimeout(t *testing.T) {
	for _, timeout := range []time.Duration{0, -time.Second} {
		if _, err := NewClient(Config{AutomationConfigDir: testTaskConfigDir, LLMBaseURL: "https://model.example.test", LLMKey: "isolated", LLMModel: "isolated", ConnectTimeout: timeout}); err == nil {
			t.Fatal("invalid connection timeout silently accepted", timeout)
		}
	}
}

func TestLLMReasoningEffortUsesConfiguredValue(t *testing.T) {
	var calls atomic.Int32
	var captured string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var request struct {
			Reasoning struct {
				Effort string `json:"effort"`
			} `json:"reasoning"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error("invalid request", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		captured = request.Reasoning.Effort
		_ = json.NewEncoder(w).Encode(providerEnvelope("completed", `{}`))
	}))
	defer server.Close()
	for _, effort := range []string{"none", "low", "medium", "high", "xhigh", "max"} {
		t.Run(effort, func(t *testing.T) {
			client, err := NewClient(Config{AutomationConfigDir: testTaskConfigs(t, effort), LLMBaseURL: server.URL, LLMKey: "isolated", LLMModel: "isolated", ConnectTimeout: time.Second})
			if err != nil {
				t.Fatal(err)
			}
			defer client.HTTP.CloseIdleConnections()
			if _, _, err := client.completion(context.Background(), completionSpec{service: checkService, outputSchema: checkOutputSchema(nil)}, "data"); err != nil || captured != effort {
				t.Fatal("configured reasoning effort was changed", captured, err)
			}
		})
	}
	before := calls.Load()
	for _, effort := range []string{"", " "} {
		t.Run("invalid "+effort, func(t *testing.T) {
			client, err := NewClient(Config{AutomationConfigDir: testTaskConfigs(t, effort), LLMBaseURL: server.URL, LLMKey: "isolated", LLMModel: "isolated", ConnectTimeout: time.Second})
			if err == nil || client != nil || !strings.Contains(err.Error(), "reasoning_effort") {
				t.Fatal("invalid reasoning effort was silently accepted", effort, err)
			}
		})
	}
	if calls.Load() != before {
		t.Fatal("invalid reasoning effort reached the provider")
	}
}

func providerEnvelope(status, content string) map[string]any {
	return map[string]any{"status": status, "output": []any{map[string]any{"type": "message", "status": "completed", "role": "assistant", "content": []any{map[string]string{"type": "output_text", "text": content}}}}, "usage": map[string]int{"total_tokens": 12}}
}

// All inference capabilities must retain their paid-response metadata even when the answer
// violates their output contract. This also exercises the common boundary without a live provider.
func TestCompletionAcceptsLargeResponsesAndValidatesEnvelope(t *testing.T) {
	envelope := providerEnvelope("completed", "{}")
	envelope["id"] = "body-response"
	raw, _ := json.Marshal(envelope)
	valid := string(raw)
	for _, tc := range []struct {
		name      string
		body      string
		wantError string
	}{
		{"valid", valid, ""},
		{"opaque reasoning ignored", `{"status":"completed","output":[{"type":"reasoning","content":{"opaque":{"vendor_block":true},"untyped_tokens":[1,{"redacted":true}]}},{"type":"message","role":"assistant","status":"completed","content":[{"type":"output_text","text":"{}"}]}]}`, ""},
		{"large reasoning with small final answer", `{"status":"completed","output":[{"type":"reasoning","content":[{"type":"reasoning_text","text":"` + strings.Repeat("x", 3*1024*1024) + `"}]},{"type":"message","role":"assistant","status":"completed","content":[{"type":"output_text","text":"{}"}]}]}`, ""},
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
				if tc.name != "valid" {
					w.Header().Set("X-Request-Id", "envelope-check")
				}
				_, _ = w.Write([]byte(tc.body))
			}))
			defer server.Close()
			client, err := NewClient(Config{AutomationConfigDir: testTaskConfigDir, ConnectTimeout: 5 * time.Second, LLMBaseURL: server.URL, LLMKey: "isolated", LLMModel: "isolated"})
			if err != nil {
				t.Fatal(err)
			}
			content, meta, err := client.completion(context.Background(), completionSpec{service: checkService, outputSchema: checkOutputSchema(nil)}, "data")
			if tc.wantError == "" {
				if err != nil || content != "{}" {
					t.Fatalf("valid completion: %q, %v", content, err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.wantError) {
				t.Fatalf("want %q error, got %v", tc.wantError, err)
			}
			wantID := "envelope-check"
			if tc.name == "valid" {
				wantID = "body-response"
			}
			if meta.RequestID != wantID {
				t.Fatal("error lost provider request metadata")
			}
		})
	}
}
