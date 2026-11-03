package llm

import (
	"time"
)

type Config struct {
	LLMBaseURL          string
	LLMKey              string
	LLMModel            string
	AutomationConfigDir string
	ConnectTimeout      time.Duration
}
