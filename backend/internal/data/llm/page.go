package llm

import "poncis/backend/internal/biz/automation"

var _ automation.PageAnalyzer = (*OpenAIClient)(nil)
var _ automation.TranslationGenerator = (*OpenAIClient)(nil)
var _ automation.TermExtractor = (*OpenAIClient)(nil)
