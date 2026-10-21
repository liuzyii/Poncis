package llm

import (
	"time"
)

type Config struct {
	LLMBaseURL      string
	LLMKey          string
	LLMModel        string
	ReasoningEffort string
	ConnectTimeout  time.Duration
}
