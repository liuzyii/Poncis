package llm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"poncis/backend/internal/biz/automation"
)

func TestTextCheckProviderContract(t *testing.T) {
	directory := testTaskConfigs(t, "low")
	writeTaskConfig(t, directory, checkService, taskConfig{Version: "contract-fixture", ReasoningEffort: "low", Prompt: `{"mission":"Check the supplied text."}`})
	for _, tc := range []struct {
		name, answer string
		bad          bool
	}{
		{"valid", `{"findings":[{"source_id":"9007199254740993","field":"translation","kind":"typo","before":"睛朗","after":"晴朗","reason":"错别字"}]}`, false},
		{"clean", `{"findings":[]}`, false},
		{"missing array", `{}`, true},
		{"null array", `{"findings":null}`, true},
		{"unknown key", `{"findings":[],"translations":[]}`, true},
		{"numeric ID", `{"findings":[{"source_id":9007199254740993}]}`, true},
		{"extra finding key", `{"findings":[{"source_id":"1","offset":3}]}`, true},
		{"trailing data", `{"findings":[]} {}`, true},
		{"markdown", "```json\n{\"findings\":[]}\n```", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var wire struct {
					Instructions string `json:"instructions"`
					Text         struct {
						Format outputSchema `json:"format"`
					} `json:"text"`
					Input []struct {
						Role    string `json:"role"`
						Content string `json:"content"`
					} `json:"input"`
				}
				if err := json.NewDecoder(r.Body).Decode(&wire); err != nil {
					t.Error(err)
					return
				}
				if len(wire.Input) != 1 || wire.Input[0].Role != "user" || wire.Text.Format.Type != "json_schema" || wire.Text.Format.Name != "text_check" || wire.Text.Format.Schema["additionalProperties"] != false {
					t.Error("bad model envelope")
				}
				if strings.Contains(wire.Instructions, "injected-private-text") || !strings.Contains(wire.Input[0].Content, "injected-private-text") || strings.Contains(wire.Input[0].Content, "translation_version") {
					t.Error("reference data/infrastructure leaked across prompt boundary")
				}
				w.Header().Set("X-Request-Id", "check-contract")
				_ = json.NewEncoder(w).Encode(providerEnvelope("completed", tc.answer))
			}))
			defer server.Close()
			client, err := NewClient(Config{AutomationConfigDir: directory, ConnectTimeout: 5 * time.Second, LLMBaseURL: server.URL, LLMKey: "isolated", LLMModel: "isolated"})
			if err != nil {
				t.Fatal(err)
			}
			out, meta, err := client.CheckText(context.Background(), automation.TextCheckInput{SourceLanguage: "ja", TargetLanguage: "zh-CN", Lines: []automation.CheckLine{{Field: automation.CheckTranslation, SourceID: 9007199254740993, Source: "injected-private-text", Target: "天气睛朗"}}})
			if (err != nil) != tc.bad {
				t.Fatalf("bad=%v err=%v", tc.bad, err)
			}
			if !tc.bad && tc.name == "valid" && (len(out) != 1 || out[0].SourceID != 9007199254740993) {
				t.Fatal("ID changed", out)
			}
			if meta.RequestID != "check-contract" || !strings.HasPrefix(meta.PromptVersion, "contract-fixture@") {
				t.Fatal("metadata lost")
			}
		})
	}
}

func TestProviderHTTPAndCancellationBoundaries(t *testing.T) {
	for _, status := range []int{401, 429, 500, 503} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(status)
				_, _ = w.Write([]byte("private provider diagnostic"))
			}))
			defer server.Close()
			client, _ := NewClient(Config{AutomationConfigDir: testTaskConfigDir, ConnectTimeout: 5 * time.Second, LLMBaseURL: server.URL, LLMKey: "isolated", LLMModel: "isolated"})
			_, _, err := client.CheckText(context.Background(), automation.TextCheckInput{})
			if err == nil || strings.Contains(err.Error(), "private provider diagnostic") {
				t.Fatal("provider failure leaked diagnostic or succeeded", err)
			}
		})
	}
	t.Run("cancel reaches transport", func(t *testing.T) {
		entered := make(chan struct{})
		release := make(chan struct{})
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			close(entered)
			select {
			case <-r.Context().Done():
			case <-release:
			}
		}))
		defer server.Close()
		defer close(release)
		client, _ := NewClient(Config{AutomationConfigDir: testTaskConfigDir, ConnectTimeout: 5 * time.Second, LLMBaseURL: server.URL, LLMKey: "isolated", LLMModel: "isolated"})
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() { _, _, err := client.CheckText(ctx, automation.TextCheckInput{}); done <- err }()
		<-entered
		cancel()
		if err := <-done; err == nil {
			t.Fatal("cancelled call succeeded")
		}
	})
}
