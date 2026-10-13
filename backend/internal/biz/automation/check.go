package automation

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/editing"
)

const maxCheckFindings = 300

type CheckRequest struct {
	FileID        int64
	FileVersionID int64
	TargetID      int64
	Drafts        []CheckDraft
}

type CheckDraft struct {
	SourceID int64
	Source   *string
	Target   *string
}

// CheckLine preserves the saved baseline and records any draft override inspected by the model.
// The client compares both before placing a suggestion in its current draft.
type CheckLine struct {
	SourceID                     int64
	SourceTextVersion            int64
	Source                       string
	TranslationID                int64
	TranslationVersion           int64
	TranslationSourceTextVersion int64
	Target                       string
	CheckedSource                *string
	CheckedTarget                *string
}

// CheckSnapshot contains only live required lines; the reader excludes archived/ignored/separator
// lines and captures the page, language pair, current translations and terms in one read snapshot.
type CheckSnapshot struct {
	Page            editing.PageState
	LanguagePair    LanguagePair
	TermBaseID      int64
	TermBaseVersion int64
	Lines           []CheckLine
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
	Kind     string
	Before   string
	After    string
	Reason   string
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
	FileID            int64
	FileVersionID     int64
	TargetID          int64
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
	if in.FileID <= 0 || in.FileVersionID <= 0 || in.TargetID <= 0 {
		return CheckReport{}, &biz.Error{Code: biz.CodeInvalid, Message: "File, active version and target are required"}
	}
	snapshot, err := s.repository.CheckSnapshot(ctx, in)
	if err != nil {
		return CheckReport{}, err
	}
	if snapshot.Page.File.ID != in.FileID || snapshot.Page.Version.ID != in.FileVersionID || snapshot.Page.File.ProjectID != snapshot.LanguagePair.ProjectID {
		return CheckReport{}, &biz.Error{Code: biz.CodeInvalid, Message: "Text check scope does not match the page"}
	}
	if err := snapshot.Page.Writable(); err != nil {
		return CheckReport{}, err
	}
	if snapshot.Page.Version.NoText {
		return CheckReport{}, &biz.Error{Code: biz.CodeConflict, Message: "Page is marked as having no translatable text"}
	}
	if snapshot.Page.File.Kind != "image" && snapshot.Page.File.Kind != "text" {
		return CheckReport{}, &biz.Error{Code: biz.CodeInvalid, Message: "File is not translatable"}
	}
	drafts, err := checkDrafts(in.Drafts, snapshot.Lines)
	if err != nil {
		return CheckReport{}, err
	}
	result := CheckReport{FileID: in.FileID, FileVersionID: in.FileVersionID, TargetID: in.TargetID,
		TermBaseID: snapshot.TermBaseID, TermBaseVersion: snapshot.TermBaseVersion,
		Lines: []CheckLine{}, Findings: []CheckFinding{}}
	effective := []CheckLine{}
	size := 0
	for _, line := range snapshot.Lines {
		checked := line
		draft := drafts[line.SourceID]
		if draft.Source != nil {
			line.CheckedSource = new(*draft.Source)
			checked.Source = *draft.Source
		}
		if draft.Target != nil {
			line.CheckedTarget = new(*draft.Target)
			checked.Target = *draft.Target
		}
		switch {
		case draft.Target == nil && line.TranslationID == 0:
			result.Skipped.Missing++
		case strings.TrimSpace(checked.Target) == "":
			result.Skipped.Blank++
		case draft.Target == nil && line.TranslationSourceTextVersion != line.SourceTextVersion:
			result.Skipped.Stale++
		default:
			result.Lines = append(result.Lines, line)
			effective = append(effective, checked)
			size += len(checked.Source) + len(checked.Target)
		}
	}
	if len(result.Lines) == 0 {
		return result, nil
	}
	// Checked prose is never silently truncated: the report describes the exact text inspected.
	if len(result.Lines) > maxItems || size > MaxReferenceBytes {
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
	result.Findings, result.Filtered, err = checkFindings(findings, effective, snapshot.Terms)
	if err != nil {
		return CheckReport{}, &biz.Error{Code: biz.CodeUnavailable, Message: "Invalid text check result", Cause: err}
	}
	return result, nil
}

func checkDrafts(values []CheckDraft, lines []CheckLine) (map[int64]CheckDraft, error) {
	invalid := func(message string) (map[int64]CheckDraft, error) {
		return nil, &biz.Error{Code: biz.CodeInvalid, Message: message}
	}
	if len(values) > maxItems {
		return invalid("Too many text check drafts")
	}
	known := make(map[int64]bool, len(lines))
	for _, line := range lines {
		known[line.SourceID] = true
	}
	out := make(map[int64]CheckDraft, len(values))
	size := 0
	for _, draft := range values {
		if !known[draft.SourceID] || (draft.Source == nil && draft.Target == nil) {
			return invalid("Text check draft must refer to a current required source and include source or target text")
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
	if len(findings) > maxCheckFindings {
		return nil, 0, fmt.Errorf("too many text check findings")
	}
	type checkText struct {
		value string
		terms []TermReference
	}
	texts := make(map[int64]checkText, len(lines))
	for _, line := range lines {
		text := checkText{value: line.Target}
		for _, term := range terms {
			if term.Source != "" && term.Target != "" && strings.Contains(line.Source, term.Source) {
				text.terms = append(text.terms, term)
			}
		}
		texts[line.SourceID] = text
	}
	kept := []CheckFinding{}
	type identity struct {
		SourceID int64
		Kind     string
		Before   string
		After    string
	}
	seen := map[identity]bool{}
	filtered := 0
	for _, finding := range findings {
		line, known := texts[finding.SourceID]
		text := line.value
		key := identity{finding.SourceID, finding.Kind, finding.Before, finding.After}
		if !known || (finding.Kind != "term" && finding.Kind != "typo") || strings.TrimSpace(finding.Before) == "" || strings.TrimSpace(finding.After) == "" || strings.TrimSpace(finding.Reason) == "" || finding.Before == finding.After || len(finding.Before) > 2000 || len(finding.After) > 2000 || len(finding.Reason) > 2000 || !strings.Contains(text, finding.Before) || seen[key] {
			filtered++
			continue
		}
		// Model fragments retain their byte budget; the whole replacement follows the saved body contract.
		if utf8.RuneCountInString(text)-utf8.RuneCountInString(finding.Before)+utf8.RuneCountInString(finding.After) > editing.MaxBodyCharacters {
			filtered++
			continue
		}
		if !checkTermFinding(finding, text, line.terms) {
			filtered++
			continue
		}
		seen[key] = true
		value := CheckFinding{TextCheckFinding: finding}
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
			if len(before)-prefix-suffix > len(term.Target) {
				// Deleting a whole sentence into one approved name is not a term correction.
				continue
			}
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
