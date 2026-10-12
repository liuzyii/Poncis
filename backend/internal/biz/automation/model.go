// Package automation owns admitted model work, its snapshots, and guarded submissions.
package automation

import (
	"context"
	"encoding/json"
	"time"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/editing"
	"poncis/backend/internal/biz/terminology"
)

const MaxReferenceBytes = 512 * 1024

type TranslationContext struct {
	Version           int            `json:"version"`
	Project           ProjectContext `json:"project"`
	TargetDescription string         `json:"target_description"`
	CurrentPage       PageContext    `json:"current_page"`
	AdjacentPages     []PageContext  `json:"adjacent_pages"`
	Truncated         bool           `json:"truncated"`
	GlossaryTruncated bool           `json:"glossary_truncated"`
}
type ProjectContext struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	SourceTitle string   `json:"source_title"`
	TargetTitle string   `json:"target_title"`
	Tags        []string `json:"tags"`
}
type PageContext struct {
	FileID        int64         `json:"file_id,string"`
	FileVersionID int64         `json:"file_version_id,string"`
	Path          string        `json:"path"`
	Relation      string        `json:"relation"`
	Sources       []ContextLine `json:"sources"`
	Truncated     bool          `json:"truncated"`
}
type ContextLine struct {
	SourceID         int64    `json:"source_id,string"`
	Content          string   `json:"content"`
	Translation      string   `json:"translation"`
	TranslationStale bool     `json:"translation_stale"`
	Selected         bool     `json:"selected"`
	X                *float64 `json:"x,omitempty"`
	Y                *float64 `json:"y,omitempty"`
	PositionType     *string  `json:"position_type,omitempty"`
	Requirement      string   `json:"requirement"`
	Truncated        bool     `json:"truncated"`
}
type ProviderSource struct {
	ID           int64
	Content      string
	OrderKey     int64
	X            *float64
	Y            *float64
	PositionType *string
}
type TermReference struct {
	ID      int64  `json:"id,string"`
	Source  string `json:"source"`
	Target  string `json:"target"`
	Tip     string `json:"tip"`
	Version int64  `json:"version"`
}
type TranslationInput struct {
	Image          []byte
	ContentType    string
	SourceLanguage string
	TargetLanguage string
	Sources        []ProviderSource
	Terms          []TermReference
	Context        *TranslationContext
	InitialPage    bool
}
type PageAnalysisInput struct {
	Image          []byte
	ContentType    string
	SourceLanguage string
	Sources        []ProviderSource
	InitialPage    bool
	Mode           string
}
type Item struct {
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
}
type PageAnalyzer interface {
	AnalyzePage(context.Context, PageAnalysisInput) (ModelResult, ModelMetadata, error)
}
type TranslationGenerator interface {
	GenerateTranslations(context.Context, TranslationInput) (ModelResult, ModelMetadata, error)
}
type TermPair struct {
	SourceID          int64 `json:"source_id,string"`
	SourceTextVersion int64 `json:"source_text_version"`
	// Zero and an empty target represent a saved original without a current translation.
	TranslationVersion int64  `json:"translation_version"`
	Source             string `json:"source"`
	Target             string `json:"target"`
}
type TermBankSnapshot struct {
	BaseID  int64           `json:"base_id,string"`
	Version int64           `json:"version"`
	Terms   []TermReference `json:"terms"`
}
type TermExtractionInput struct {
	ProjectID int64            `json:"project_id,string"`
	TargetID  int64            `json:"target_id,string"`
	Pairs     []TermPair       `json:"pairs"`
	Existing  TermBankSnapshot `json:"existing"`
}
type ProposedTerm struct {
	Source string `json:"source"`
	Target string `json:"target"`
	Tip    string `json:"tip"`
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
type Replacement struct {
	TranslationID   int64 `json:"translation_id,string"`
	ExpectedVersion int64 `json:"expected_version"`
}
type StartInput struct {
	TargetID    int64         `json:"target_id,string"`
	ScopeFileID *int64        `json:"scope_file_id,omitempty,string"`
	Replace     []Replacement `json:"replace,omitempty"`
	// ExistingSourcesOnly separates text translation from image discovery and explicit replacement.
	ExistingSourcesOnly bool `json:"existing_sources_only,omitempty"`
}
type AnalyzeArguments struct {
	FileVersionID    int64  `json:"file_version_id,string"`
	SourceSetVersion int64  `json:"source_set_version"`
	Mode             string `json:"mode"`
	Overwrite        bool   `json:"overwrite"`
}

// AnalyzeProjectArguments admits a whole chapter in its canonical page order.
// Page and source versions are captured on the server, never supplied by the client.
type AnalyzeProjectArguments struct {
	Mode      string `json:"mode"`
	Overwrite bool   `json:"overwrite"`
}
type ExtractTermsArguments struct {
	TargetID int64 `json:"target_id,string"`
	Force    bool  `json:"force"`
}
type CurrentText struct {
	ID       int64
	Version  int64
	Content  string
	Selected bool
}
type SourceInput struct {
	Source  editing.Source
	Current *CurrentText
	Replace *Replacement
}
type Input struct {
	FileID           int64
	FileVersionID    int64
	AssetID          int64
	SourceSetVersion int64
	SourceLanguage   string
	TargetLanguage   string
	Sources          []SourceInput
	Terms            []TermReference
	InitialPage      bool
	Context          *TranslationContext
}
type PrefillTask struct {
	ID            int64
	ProjectID     int64
	FileVersionID int64
	TargetID      int64
	InitiatedBy   int64
	Status        string
	Input         Input
	Result        *ModelResult
	Applied       map[string]int64
	FilledCount   int
	SkippedCount  int
	RequestKey    string
	Attempt       int
	Metadata      *ModelMetadata
	Error         *string
	CreatedAt     time.Time
}
type AnalysisSnapshot struct {
	SourceLanguage string
	AssetID        int64
	Sources        []editing.Source
	InitialPage    bool
}
type AnalysisTask struct {
	ID            int64
	ProjectID     int64
	FileID        int64
	FileVersionID int64
	InitiatedBy   int64
	Arguments     AnalyzeArguments
	Snapshot      AnalysisSnapshot
	Result        *ModelResult
	Applied       map[string]int64
	Metadata      *ModelMetadata
	Status        string
	FilledCount   int
	SkippedCount  int
	Error         *string
	CreatedAt     time.Time
}
type LanguagePair struct {
	ProjectID    int64
	ProjectSetID int64
	Source       string
	Target       string
}
type ExtractionState struct {
	Base    terminology.Base
	Running bool
	Token   *string
	Hash    string
	Result  *TermExtractionResult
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
	Cached    bool
}
