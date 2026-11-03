package llm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

const testTaskConfigDir = "../../../configs/automation"

func writeTaskConfig(t *testing.T, directory string, service taskService, config taskConfig) {
	t.Helper()
	raw, err := yaml.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, string(service)+".yaml"), raw, 0600); err != nil {
		t.Fatal(err)
	}
}

func testTaskConfigs(t *testing.T, effort string) string {
	t.Helper()
	directory := t.TempDir()
	for _, service := range taskServices {
		raw, err := os.ReadFile(filepath.Join(testTaskConfigDir, string(service)+".yaml"))
		if err != nil {
			t.Fatal(err)
		}
		var config taskConfig
		if err := yaml.Unmarshal(raw, &config); err != nil {
			t.Fatal(err)
		}
		config.ReasoningEffort = effort
		writeTaskConfig(t, directory, service, config)
	}
	return directory
}

func TestTaskConfigurationsReloadIndependentlyAtRequestBoundary(t *testing.T) {
	var requests []struct{ Model, Instructions, Effort string }
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Model, Instructions string
			Reasoning           struct{ Effort string }
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
		}
		requests = append(requests, struct{ Model, Instructions, Effort string }{request.Model, request.Instructions, request.Reasoning.Effort})
		_ = json.NewEncoder(w).Encode(providerEnvelope("completed", `{}`))
	}))
	defer server.Close()
	directory := testTaskConfigs(t, "none")
	client, err := NewClient(Config{AutomationConfigDir: directory, LLMBaseURL: server.URL, LLMKey: "isolated", LLMModel: "shared-model", ConnectTimeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	call := func(service taskService) string {
		t.Helper()
		_, meta, err := client.completion(context.Background(), completionSpec{service: service, outputSchema: checkOutputSchema(nil)}, "reference")
		if err != nil {
			t.Fatal(err)
		}
		return meta.PromptVersion
	}
	translationVersion := call(translationService)
	checkVersion := call(checkService)
	updatedPrompt := "{\n  \"mission\": \"updated prompt\",\n  \"rule\": [\"second line\"]\n}"
	writeTaskConfig(t, directory, checkService, taskConfig{Version: "text-check-v11", Model: "check-model", ReasoningEffort: "high", Prompt: updatedPrompt})
	updatedVersion := call(checkService)
	if updatedVersion == checkVersion || !strings.HasPrefix(updatedVersion, "text-check-v11@") || call(translationService) != translationVersion {
		t.Fatal("configuration identity changed across unrelated tasks or failed to track an edit")
	}
	if got := requests[2]; got.Model != "check-model" || got.Effort != "high" || got.Instructions != updatedPrompt {
		t.Fatal("existing client did not use the updated task configuration", got)
	}
	if requests[0] != requests[3] || requests[0].Model != "shared-model" || requests[0].Effort != "none" {
		t.Fatal("task override leaked into the shared configuration")
	}
	if err := os.WriteFile(filepath.Join(directory, "text-check.yaml"), []byte("prompt: [unfinished"), 0600); err != nil {
		t.Fatal(err)
	}
	_, _, err = client.completion(context.Background(), completionSpec{service: checkService}, "reference")
	if err == nil || len(requests) != 4 {
		t.Fatal("invalid edit reached the provider or silently reused old configuration", err)
	}
	writeTaskConfig(t, directory, checkService, taskConfig{Version: "fixed", ReasoningEffort: "low", Prompt: "fixed prompt"})
	if !strings.HasPrefix(call(checkService), "fixed@") {
		t.Fatal("corrected file required a client restart")
	}
}

func TestTaskConfigurationRejectsInvalidFilesAtStartup(t *testing.T) {
	for _, content := range []string{
		`{}`, `null`,
		"version: v\nreasoning_effort: low\nprompt: ' '",
		"version: v\nreasoning_effort: low\nprompt: valid\nmodel: ' '",
	} {
		t.Run(content, func(t *testing.T) {
			directory := testTaskConfigs(t, "none")
			if err := os.WriteFile(filepath.Join(directory, "text-check.yaml"), []byte(content), 0600); err != nil {
				t.Fatal(err)
			}
			_, err := NewClient(Config{AutomationConfigDir: directory, LLMBaseURL: "https://model.example.test", LLMKey: "isolated", LLMModel: "isolated", ConnectTimeout: time.Second})
			if err == nil || !strings.Contains(err.Error(), "text-check.yaml") {
				t.Fatal("invalid file must identify the affected task", err)
			}
		})
	}
}
