package llm

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"poncis/backend/internal/configfile"
)

type taskService string

const (
	recognitionService taskService = "source-extraction"
	translationService taskService = "translation"
	termsService       taskService = "term-extraction"
	checkService       taskService = "text-check"
)

var taskServices = [...]taskService{recognitionService, translationService, termsService, checkService}

// taskConfig is one inference request's immutable configuration. Files are read
// afresh for each call; no watcher, shared mutable cache or compiled prompt exists.
type taskConfig struct {
	Version         string `yaml:"version"`
	Model           string `yaml:"model,omitempty"`
	ReasoningEffort string `yaml:"reasoning_effort"`
	Prompt          string `yaml:"prompt"`
}

func readTaskConfig(directory string, service taskService) (taskConfig, error) {
	var config taskConfig
	switch service {
	case recognitionService, translationService, termsService, checkService:
	default:
		return config, fmt.Errorf("unknown automation service %q", service)
	}
	path := filepath.Join(directory, string(service)+".yaml")
	raw, err := os.ReadFile(path)
	if err != nil {
		return config, fmt.Errorf("read automation configuration %s: %w", path, err)
	}
	err = configfile.DecodeYAML(raw, &config)
	if err == nil && (strings.TrimSpace(config.Version) == "" || strings.TrimSpace(config.ReasoningEffort) == "" || strings.TrimSpace(config.Prompt) == "") {
		err = fmt.Errorf("version, reasoning_effort and nonempty prompt are required")
	}
	if err == nil && config.Model != "" && strings.TrimSpace(config.Model) == "" {
		err = fmt.Errorf("model must be omitted or nonblank")
	}
	if err != nil {
		return taskConfig{}, fmt.Errorf("invalid automation configuration %s: %w", path, err)
	}
	// Include the exact file identity even when an operator keeps the human version.
	digest := sha256.Sum256(raw)
	config.Version = fmt.Sprintf("%s@%x", config.Version, digest[:6])
	return config, nil
}
