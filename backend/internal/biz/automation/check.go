package automation

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"unicode/utf8"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/editing"
)

const MaxCheckFindings = 300

type CheckRequest struct {
	PageID int64
	Drafts []CheckDraft
}

type CheckDraft struct {
	SourceID int64
	Source   *string
	Target   *string
	Proof    *string
}

const (
	CheckTranslation = "translation"
	CheckProof       = "proof"
)

// CheckSource contains both independently editable target texts for a source.
type CheckSource struct {
	SourceID      int64
	Source        string
	TranslationID int64
	Target        string
	ProofID       int64
	Proof         string
}

// CheckLine preserves the saved baseline and records any draft override inspected by the model.
// The client compares both before placing a suggestion in its current draft.
type CheckLine struct {
	SourceID      int64
	Source        string
	Field         string
	RecordID      int64
	Target        string
	CheckedSource *string
	CheckedTarget *string
}

// CheckSnapshot contains only required lines; the reader excludes derived separators
// lines and captures the page, language pair, current translations and terms in one read snapshot.
type CheckSnapshot struct {
	Page            editing.PageState
	LanguagePair    LanguagePair
	TermBaseID      int64
	TermBaseVersion int64
	Lines           []CheckSource
	Terms           []TermReference
}

type CheckRepository interface {
	CheckSnapshot(context.Context, CheckRequest) (CheckSnapshot, error)
}

type TextCheckInput struct {
	SourceLanguage string
	TargetLanguage string
	Lines          []CheckLine
	Terms          []TermReference
}

type TextCheckFinding struct {
	SourceID int64
	Field    string
	Kind     string
	Before   string
	After    string
	Reason   string
}

type checkTextKey struct {
	SourceID int64
	Field    string
}

type TextChecker interface {
	CheckText(context.Context, TextCheckInput) ([]TextCheckFinding, ModelMetadata, error)
}

type CheckFinding struct {
	TextCheckFinding
	// Replacement is a whole-line suggestion only when Before has exactly one occurrence. Empty
	// means the fragment is ambiguous and the user must locate and edit it manually.
	Replacement string
}

type CheckSkipped struct {
	Missing int
	Blank   int
	Stale   int
}

type CheckReport struct {
	PageID            int64
	TermBaseID        int64
	TermBaseVersion   int64
	Lines             []CheckLine
	Findings          []CheckFinding
	Skipped           CheckSkipped
	Filtered          int
	GlossaryTruncated bool
	Metadata          ModelMetadata
}

// CheckService is deliberately read-only: no editing writer, task queue or persistence command
// can be reached by this workflow. Suggestions require a later, ordinary human editing action.
type CheckService struct {
	repository CheckRepository
	checker    TextChecker
}

func NewCheckService(repository CheckRepository, checker TextChecker) (*CheckService, error) {
	if repository == nil {
		return nil, errors.New("text checks require a snapshot repository")
	}
	return &CheckService{repository: repository, checker: checker}, nil
}

func (s *CheckService) Check(ctx context.Context, in CheckRequest) (CheckReport, error) {
	if in.PageID <= 0 {
		return CheckReport{}, &biz.Error{Code: biz.CodeInvalid, Message: "page_id is required"}
	}
	snapshot, err := s.repository.CheckSnapshot(ctx, in)
	if err != nil {
		return CheckReport{}, err
	}
	if snapshot.Page.Page.ID != in.PageID || snapshot.Page.Page.ProjectID != snapshot.LanguagePair.ProjectID {
		return CheckReport{}, &biz.Error{Code: biz.CodeInvalid, Message: "Text check scope does not match the page"}
	}
	if err := snapshot.Page.Writable(); err != nil {
		return CheckReport{}, err
	}
	if snapshot.Page.Page.Kind != "image" && snapshot.Page.Page.Kind != "text" {
		return CheckReport{}, &biz.Error{Code: biz.CodeInvalid, Message: "File is not translatable"}
	}
	drafts, err := checkDrafts(in.Drafts, snapshot.Lines)
	if err != nil {
		return CheckReport{}, err
	}
	result := CheckReport{PageID: in.PageID,
		TermBaseID: snapshot.TermBaseID, TermBaseVersion: snapshot.TermBaseVersion,
		Lines: []CheckLine{}, Findings: []CheckFinding{}}
	effective := []CheckLine{}
	size := 0
	for _, source := range snapshot.Lines {
		draft := drafts[source.SourceID]
		start := len(result.Lines)
		for _, target := range []struct {
			field string
			id    int64
			text  string
			draft *string
		}{
			{CheckTranslation, source.TranslationID, source.Target, draft.Target},
			{CheckProof, source.ProofID, source.Proof, draft.Proof},
		} {
			line := CheckLine{SourceID: source.SourceID, Source: source.Source, Field: target.field, RecordID: target.id, Target: target.text}
			targetDraft := target.draft
			checked := line
			if draft.Source != nil {
				line.CheckedSource = new(*draft.Source)
				checked.Source = *draft.Source
			}
			if targetDraft != nil {
				line.CheckedTarget = new(*targetDraft)
				checked.Target = *targetDraft
			}
			switch {
			case targetDraft == nil && line.RecordID == 0, strings.TrimSpace(checked.Target) == "":
				continue
			default:
				result.Lines = append(result.Lines, line)
				effective = append(effective, checked)
				size += len(checked.Source) + len(checked.Target)
			}
		}
		if len(result.Lines) == start {
			if source.TranslationID == 0 && source.ProofID == 0 && draft.Target == nil && draft.Proof == nil {
				result.Skipped.Missing++
			} else {
				result.Skipped.Blank++
			}
		}
	}
	if len(result.Lines) == 0 {
		return result, nil
	}
	// Checked prose is never silently truncated: the report describes the exact text inspected.
	if len(result.Lines) > 2*MaxModelItems || size > MaxReferenceBytes {
		return CheckReport{}, &biz.Error{Code: biz.CodeInvalid, Message: "Page text is too large for one check"}
	}
	if s.checker == nil {
		return CheckReport{}, &biz.Error{Code: biz.CodeUnavailable, Message: "Text check model is not configured"}
	}
	terms, truncated := checkTerms(snapshot.Terms, effective)
	result.GlossaryTruncated = truncated
	findings, metadata, err := s.checker.CheckText(ctx, TextCheckInput{
		SourceLanguage: snapshot.LanguagePair.Source,
		TargetLanguage: snapshot.LanguagePair.Target,
		Lines:          effective,
		Terms:          terms,
	})
	if ctx.Err() != nil {
		return CheckReport{}, ctx.Err()
	}
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return CheckReport{}, err
		}
		return CheckReport{}, &biz.Error{Code: biz.CodeUnavailable, Message: "Text check failed; retry explicitly", Cause: err}
	}
	result.Metadata = metadata
	findings, repairs := repairCheckFindings(effective, findings)
	if repairs.Any() {
		slog.InfoContext(ctx, "Text check repair", "dropped_unknown", repairs.DroppedUnknown,
			"dropped_invalid", repairs.DroppedInvalid, "dropped_duplicate", repairs.DroppedDuplicate, "dropped_overflow", repairs.DroppedOverflow)
	}
	result.Findings, result.Filtered, err = checkFindings(findings, effective, snapshot.Terms)
	if err != nil {
		return CheckReport{}, &biz.Error{Code: biz.CodeUnavailable, Message: "Invalid text check result", Cause: err}
	}
	return result, nil
}

func checkDrafts(values []CheckDraft, lines []CheckSource) (map[int64]CheckDraft, error) {
	invalid := func(message string) (map[int64]CheckDraft, error) {
		return nil, &biz.Error{Code: biz.CodeInvalid, Message: message}
	}
	if len(values) > MaxModelItems {
		return invalid("Too many text check drafts")
	}
	known := make(map[int64]bool, len(lines))
	for _, line := range lines {
		known[line.SourceID] = true
	}
	out := make(map[int64]CheckDraft, len(values))
	size := 0
	for _, draft := range values {
		if !known[draft.SourceID] || (draft.Source == nil && draft.Target == nil && draft.Proof == nil) {
			return invalid("Text check draft must refer to a current required source and include source, translation or proof text")
		}
		if _, duplicate := out[draft.SourceID]; duplicate {
			return invalid("Duplicate text check draft source")
		}
		if draft.Source != nil {
			size += len(*draft.Source)
		}
		if draft.Target != nil {
			size += len(*draft.Target)
		}
		if draft.Proof != nil {
			size += len(*draft.Proof)
		}
		if size > MaxReferenceBytes {
			return invalid("Text check drafts are too large")
		}
		out[draft.SourceID] = draft
	}
	return out, nil
}

// Relevant terms are chosen before the glossary budget is applied, so unrelated early entries do
// not displace the names actually present on this page.
func checkTerms(terms []TermReference, lines []CheckLine) ([]TermReference, bool) {
	relevant := []TermReference{}
	for _, term := range terms {
		for _, line := range lines {
			if (term.Source != "" && strings.Contains(line.Source, term.Source)) || (term.Target != "" && strings.Contains(line.Target, term.Target)) {
				relevant = append(relevant, term)
				break
			}
		}
	}
	return boundTerms(relevant)
}

func checkFindings(findings []TextCheckFinding, lines []CheckLine, terms []TermReference) ([]CheckFinding, int, error) {
	if err := ResultLimit[TextCheckFinding](MaxCheckFindings).Validate(findings); err != nil {
		return nil, 0, err
	}
	type checkText struct {
		value string
		terms []TermReference
	}
	texts := make(map[checkTextKey]checkText, len(lines))
	for _, line := range lines {
		text := checkText{value: line.Target}
		for _, term := range terms {
			if term.Source != "" && term.Target != "" && strings.Contains(line.Source, term.Source) {
				text.terms = append(text.terms, term)
			}
		}
		texts[checkTextKey{line.SourceID, line.Field}] = text
	}
	kept := []CheckFinding{}
	type identity struct {
		SourceID int64
		Field    string
		Kind     string
		Before   string
		After    string
	}
	seen := map[identity]bool{}
	filtered := 0
	rules := ValidationRules[TextCheckFinding]{
		ValidationRule[TextCheckFinding](func(finding TextCheckFinding) error {
			line, known := texts[checkTextKey{finding.SourceID, finding.Field}]
			if !known || (finding.Kind != "term" && finding.Kind != "typo") || finding.Before == "" || finding.Before == finding.After || !strings.Contains(line.value, finding.Before) {
				return invalidResult("check_evidence", "", finding.SourceID, "A check must identify a supplied line, a supported kind and a changed fragment occurring in its translation")
			}
			return nil
		}),
		ValidationRule[TextCheckFinding](func(finding TextCheckFinding) error {
			text := texts[checkTextKey{finding.SourceID, finding.Field}].value
			if utf8.RuneCountInString(text)-utf8.RuneCountInString(finding.Before)+utf8.RuneCountInString(finding.After) > editing.MaxBodyCharacters {
				return invalidResult("check_body", "", finding.SourceID, "The corrected translation exceeds the saved body limit")
			}
			return nil
		}),
		ValidationRule[TextCheckFinding](func(finding TextCheckFinding) error {
			line := texts[checkTextKey{finding.SourceID, finding.Field}]
			if !checkTermFinding(finding, line.value, line.terms) {
				return invalidResult("check_terminology", "", finding.SourceID, "A correction must preserve approved terms and restore a matched term for terminology findings")
			}
			return nil
		}),
		ValidationRule[TextCheckFinding](func(finding TextCheckFinding) error {
			if seen[identity{finding.SourceID, finding.Field, finding.Kind, finding.Before, finding.After}] {
				return invalidResult("check_unique", "", finding.SourceID, "The same correction must occur only once")
			}
			return nil
		}),
	}
	for _, finding := range findings {
		if err := rules.Validate(finding); err != nil {
			filtered++
			continue
		}
		seen[identity{finding.SourceID, finding.Field, finding.Kind, finding.Before, finding.After}] = true
		value := CheckFinding{TextCheckFinding: finding}
		text := texts[checkTextKey{finding.SourceID, finding.Field}].value
		if strings.Count(text, finding.Before) == 1 {
			value.Replacement = strings.Replace(text, finding.Before, finding.After, 1)
		}
		kept = append(kept, value)
	}
	return kept, filtered, nil
}

// A terminology finding may only restore a bank translation for a source term present on this
// line. Both finding kinds preserve already-correct terminology, regardless of writing system.
func checkTermFinding(finding TextCheckFinding, text string, terms []TermReference) bool {
	for _, term := range terms {
		if changesCheckTerm(text, finding.Before, finding.After, term.Target) {
			return false
		}
	}
	return finding.Kind != "term" || restoresCheckTerm(text, finding.Before, finding.After, terms)
}

func checkChangeWindow(before, after string) (prefix, suffix int) {
	for prefix < len(before) && prefix < len(after) && before[prefix] == after[prefix] {
		prefix++
	}
	for suffix < len(before)-prefix && suffix < len(after)-prefix && before[len(before)-suffix-1] == after[len(after)-suffix-1] {
		suffix++
	}
	return prefix, suffix
}

func restoresCheckTerm(text, before, after string, terms []TermReference) bool {
	prefix, suffix := checkChangeWindow(before, after)
	for offset := 0; offset < len(text); {
		found := strings.Index(text[offset:], before)
		if found < 0 {
			break
		}
		start := offset + found
		for _, term := range terms {
			left := max(0, start-len(term.Target)+1)
			right := min(len(text), start+len(before)+len(term.Target)-1)
			candidate := text[left:start] + after + text[start+len(before):right]
			changeStart, changeEnd := start-left+prefix, start-left+len(after)-suffix
			for at := 0; at < len(candidate); {
				matched := strings.Index(candidate[at:], term.Target)
				if matched < 0 {
					break
				}
				termStart := at + matched
				termEnd := termStart + len(term.Target)
				inside := termStart <= changeStart && changeEnd <= termEnd
				if changeStart == changeEnd {
					inside = termStart < changeStart && changeEnd < termEnd
				}
				if inside && text[left+termStart:left+termEnd+len(before)-len(after)] != term.Target {
					return true
				}
				at = termStart + 1
			}
		}
		offset = start + len(before)
	}
	return false
}

func changesCheckTerm(text, before, after, term string) bool {
	if !strings.Contains(text, term) {
		return false
	}
	// Ignore the unchanged prefix/suffix, so correcting punctuation alongside a term is allowed.
	prefix, suffix := checkChangeWindow(before, after)
	for offset := 0; offset < len(text); {
		found := strings.Index(text[offset:], before)
		if found < 0 {
			break
		}
		start := offset + found
		// This window contains exactly the term occurrences intersecting the edited bytes. An
		// insertion at a term boundary does not intersect it; insertion inside the term does.
		left := max(0, start+prefix-len(term)+1)
		right := min(len(text), start+len(before)-suffix+len(term)-1)
		if strings.Contains(text[left:right], term) {
			return true
		}
		offset = start + len(before)
	}
	return false
}
