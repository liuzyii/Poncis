package llm

import (
	"context"
	"poncis/backend/internal/biz/automation"
)

// modelInput is the adapter's private wire reference; it is never an application command.
type modelInput struct {
	Image          []byte
	ContentType    string
	SourceLanguage string
	TargetLanguage string
	Sources        []automation.ProviderSource
	Terms          []automation.TermReference
	Context        *automation.TranslationContext
	InitialPage    bool
	AnalysisMode   string
}

var _ automation.PageAnalyzer = (*OpenAIClient)(nil)
var _ automation.TranslationGenerator = (*OpenAIClient)(nil)
var _ automation.TermExtractor = (*OpenAIClient)(nil)

// AnalyzePage adapts the explicit recognition capability to this provider's private request.
func (c *OpenAIClient) AnalyzePage(ctx context.Context, input automation.PageAnalysisInput) (automation.ModelResult, automation.ModelMetadata, error) {
	// The operation mode travels with the recognition call, never with a translation call.
	return c.generate(ctx, modelInput{
		Image:          input.Image,
		ContentType:    input.ContentType,
		SourceLanguage: input.SourceLanguage,
		Sources:        input.Sources,
		InitialPage:    input.InitialPage,
		AnalysisMode:   input.Mode,
	})
}

// GenerateTranslations adapts the explicit translation capability, without exposing operation switches.
func (c *OpenAIClient) GenerateTranslations(ctx context.Context, input automation.TranslationInput) (automation.ModelResult, automation.ModelMetadata, error) {
	return c.generate(ctx, modelInput{
		Image:          input.Image,
		ContentType:    input.ContentType,
		SourceLanguage: input.SourceLanguage,
		TargetLanguage: input.TargetLanguage,
		Sources:        input.Sources,
		Terms:          input.Terms,
		Context:        input.Context,
		InitialPage:    input.InitialPage,
	})
}
