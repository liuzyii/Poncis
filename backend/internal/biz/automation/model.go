// Package automation owns admitted model work, its snapshots, and guarded submissions.
package automation

import (
	"context"
	"encoding/json"
	"errors"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/editing"
	"poncis/backend/internal/biz/tasks"
	"poncis/backend/internal/biz/terminology"
)

const MaxReferenceBytes = 512 * 1024

// ErrInvalidModelOutput identifies an unusable inference result independently of provider wording.
var ErrInvalidModelOutput = errors.New("invalid model output")

// ModelOutputError retains only a fixed diagnostic category, never provider text.
type ModelOutputError uint8

const (
	ModelOutputEnvelope ModelOutputError = iota + 1
	ModelOutputIncomplete
	ModelOutputMessage
	ModelOutputEmpty
	ModelOutputCodeFence
	ModelOutputJSONSyntax
	ModelOutputJSONType
	ModelOutputUnknownField
	ModelOutputDuplicateField
	ModelOutputFieldNameCase
	ModelOutputMissingItems
	ModelOutputMissingItemFields
	ModelOutputTrailingData
)

func (e ModelOutputError) Error() string {
	detail := "response did not match the required output contract"
	switch e {
	case ModelOutputEnvelope:
		detail = "invalid model response envelope"
	case ModelOutputIncomplete:
		detail = "model response was not completed"
	case ModelOutputMessage:
		detail = "model returned unexpected output message"
	case ModelOutputEmpty:
		detail = "model returned no text"
	case ModelOutputCodeFence:
		detail = "response contains a Markdown code fence"
	case ModelOutputJSONSyntax:
		detail = "invalid JSON syntax"
	case ModelOutputJSONType:
		detail = "invalid JSON field type"
	case ModelOutputUnknownField:
		detail = "unexpected JSON field"
	case ModelOutputDuplicateField:
		detail = "duplicate JSON field"
	case ModelOutputFieldNameCase:
		detail = "incorrect JSON field name case"
	case ModelOutputMissingItems:
		detail = "missing items array"
	case ModelOutputMissingItemFields:
		detail = "item requires content and a complete position"
	case ModelOutputTrailingData:
		detail = "unexpected trailing data"
	}
	return ErrInvalidModelOutput.Error() + ": " + detail
}
func (e ModelOutputError) Unwrap() error { return ErrInvalidModelOutput }

// RetryableModelError marks a temporary provider failure. The application owns
// the total attempt budget; adapters never retry a paid inference themselves.
type RetryableModelError struct{ Cause error }

func (e *RetryableModelError) Error() string { return e.Cause.Error() }
func (e *RetryableModelError) Unwrap() error { return e.Cause }

type TranslationContext struct {
	Version           int            `json:"version"`
	Project           ProjectContext `json:"project"`
	CurrentPage       PageContext    `json:"current_page"`
	AdjacentPages     []PageContext  `json:"adjacent_pages"`
	Truncated         bool           `json:"truncated"`
	GlossaryTruncated bool           `json:"glossary_truncated"`
}
type ProjectContext struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}
type PageContext struct {
	PageID    int64         `json:"page_id,string"`
	Path      string        `json:"path"`
	Relation  string        `json:"relation"`
	Sources   []ContextLine `json:"sources"`
	Truncated bool          `json:"truncated"`
}
type ContextLine struct {
	SourceID     int64    `json:"source_id,string"`
	Content      string   `json:"content"`
	Translation  string   `json:"translation"`
	X            *float64 `json:"x,omitempty"`
	Y            *float64 `json:"y,omitempty"`
	PositionType *string  `json:"position_type,omitempty"`
	Requirement  string   `json:"requirement"`
	Truncated    bool     `json:"truncated"`
}
type ProviderSource struct {
	ID           int64
	Content      string
	Order        int64
	X            *float64
	Y            *float64
	PositionType *string
}
type TermReference struct {
	Source string `json:"source"`
	Target string `json:"target"`
	Tip    string `json:"tip"`
	Type   int    `json:"type"`
}
type TranslationInput struct {
	Image          []byte
	ContentType    string
	SourceLanguage string
	TargetLanguage string
	Sources        []ProviderSource
	Terms          []TermReference
	Context        *TranslationContext
}
type PageAnalysisInput struct {
	Image          []byte
	ContentType    string
	SourceLanguage string
}

// PageRecognition initializes an empty page in reading order. The application
// assigns identities and order; the model supplies only original text and position.
type OriginalRecognition struct {
	Content      string
	X            *float64
	Y            *float64
	PositionType *string
}
type PageRecognition struct {
	Items []OriginalRecognition
}
type Item struct {
	Order        *int64   `json:"order,omitempty"`
	ItemKey      string   `json:"item_key"`
	SourceID     *int64   `json:"source_id,omitempty,string"`
	Content      *string  `json:"content,omitempty"`
	X            *float64 `json:"x,omitempty"`
	Y            *float64 `json:"y,omitempty"`
	PositionType *string  `json:"position_type,omitempty"`
	Translation  string   `json:"translation"`
}
type ModelResult struct {
	Items []Item `json:"items"`
}
type ModelMetadata struct {
	Model         string          `json:"model"`
	PromptVersion string          `json:"prompt_version"`
	Usage         json.RawMessage `json:"usage,omitempty"`
	RequestID     string          `json:"request_id,omitempty"`
	Attempts      int             `json:"attempts"`
}
type PageAnalyzer interface {
	AnalyzePage(context.Context, PageAnalysisInput) (PageRecognition, ModelMetadata, error)
}
type TranslationGenerator interface {
	GenerateTranslations(context.Context, TranslationInput) (ModelResult, ModelMetadata, error)
}
type TermPair struct {
	// A saved original is required; translation and independent proof are optional evidence.
	Source string `json:"source"`
	Target string `json:"target"`
	Proof  string `json:"proof"`
}
type TermBankSnapshot struct {
	BaseID int64           `json:"base_id,string"`
	Terms  []TermReference `json:"terms"`
}
type TermExtractionInput struct {
	ProjectID      int64            `json:"project_id,string"`
	Pairs          []TermPair       `json:"pairs"`
	Existing       TermBankSnapshot `json:"existing"`
	ContextTerms   []ProposedTerm   `json:"context_terms,omitempty"`
	SourceLanguage string           `json:"source_language"`
	TargetLanguage string           `json:"target_language"`
}
type ProposedTerm struct {
	Source string `json:"source"`
	Target string `json:"target"`
	Tip    string `json:"tip"`
	Type   int    `json:"type"`
}
type TermExtractor interface {
	ExtractTerms(context.Context, TermExtractionInput) ([]ProposedTerm, ModelMetadata, error)
}

// Admission is constructed from one entry capability snapshot, never from model arguments.
type Admission struct {
	Actor              biz.Actor
	CanEditSource      bool
	CanEditTranslation bool
}
type StartInput struct {
	ScopePageID *int64 `json:"scope_page_id,omitempty,string"`
}

type CurrentText struct {
	ID      int64
	Content string
}
type SourceInput struct {
	Source  editing.Source
	Current *CurrentText
}
type Input struct {
	PageID         int64
	AssetID        int64
	SourceLanguage string
	TargetLanguage string
	Sources        []SourceInput
	Terms          []TermReference
	Context        *TranslationContext
}
type PrefillTask struct {
	tasks.Base
	PageID int64
	// Scope is read from the admitting task group, not stored on the page task.
	Scope string
	// Input and Result exist only for the current execution and direct result delivery.
	Input  Input
	Result *ModelResult
}
type AnalysisSnapshot struct {
	PageID         int64 // Current page identity, held only during execution and delivery.
	SourceLanguage string
	AssetID        int64
}
type AnalysisTask struct {
	tasks.Base
	PageID int64
	Scope  string // Derived from its task group; all execution belongs to the engine.
	// Snapshot and Result are transient execution/delivery data, never stored in task tables.
	Snapshot AnalysisSnapshot
	Result   *ModelResult
}

func (t PrefillTask) Metadata() tasks.Metadata {
	t.Base.Kind = tasks.KindPrefill
	return t.Base
}

func (t AnalysisTask) Metadata() tasks.Metadata {
	t.Base.Kind = tasks.KindAnalysis
	return t.Base
}

func (t PrefillTask) Actions(ctx tasks.ActionContext) tasks.Actions {
	p := ctx.Access.Projects[t.ProjectID]
	actions := t.Base.Evaluate(ctx, p.Read && p.Translation && p.Prefill, p.Read && p.Prefill)
	actions.RequiresDirectRetry = ctx.Scope == "page"
	if ctx.GroupAction && actions.RequiresDirectRetry {
		actions.CanRetry = false
	}
	return actions
}

func (t AnalysisTask) Actions(ctx tasks.ActionContext) tasks.Actions {
	p := ctx.Access.Projects[t.ProjectID]
	actions := t.Base.Evaluate(ctx, p.Read && p.Source && p.Prefill, p.Read && p.Prefill)
	actions.RequiresDirectRetry = ctx.Scope == "page"
	if ctx.GroupAction && actions.RequiresDirectRetry {
		actions.CanRetry = false
	}
	return actions
}

var (
	_ tasks.Task = PrefillTask{}
	_ tasks.Task = AnalysisTask{}
)

type LanguagePair struct {
	ProjectID    int64
	ProjectSetID int64
	Source       string
	Target       string
}
type AddedTerms struct {
	Count int
	Terms []terminology.Term
}
type TermExtractionResult struct {
	BaseID    int64
	Proposals []ProposedTerm
	Added     AddedTerms
	Existed   int
	Conflicts []terminology.Conflict
	Filtered  int
	// Disagreements with unsaved references must not be mistaken for formal standards.
	UnconfirmedSources []string
}
