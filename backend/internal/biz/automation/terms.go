package automation

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/terminology"
)

// MaxProposedTerms bounds one chapter's model output and its reviewed submission.
const MaxProposedTerms = 50

// ExtractionWriter contains the reads and commands used when reviewed terminology is saved.
// Its terminology writer shares the transaction that verifies the chapter's own shared bank.
type ExtractionWriter interface {
	LockProject(context.Context, int64) (bool, error)
	ExtractionBase(context.Context, int64) (terminology.Base, error)
	Terms(context.Context, int64) (terminology.Writer, error)
}

type TermExtractionRepository interface {
	WithinExtraction(context.Context, int64, func(ExtractionWriter) error) error
}

type TermExtractionService struct {
	repository TermExtractionRepository
}

// Reviewed proposals can be saved independently of model configuration or task execution.
func NewTermExtractionService(repository TermExtractionRepository) (*TermExtractionService, error) {
	if repository == nil {
		return nil, errors.New("term extraction service requires a repository")
	}
	return &TermExtractionService{repository: repository}, nil
}

// ApplyTerms explicitly saves reviewed proposals in the chapter's own shared glossary.
func (s *TermExtractionService) ApplyTerms(ctx context.Context, actor biz.Actor, projectID, baseID int64, terms []ProposedTerm) (TermExtractionResult, error) {
	terms = slices.Clone(terms)
	out := TermExtractionResult{BaseID: baseID, Proposals: terms, Added: AddedTerms{Terms: []terminology.Term{}}, Conflicts: []terminology.Conflict{}}
	if actor.ID <= 0 {
		return out, &biz.Error{Code: biz.CodeInvalid, Message: "Term author required"}
	}
	if baseID <= 0 || len(terms) > MaxProposedTerms {
		return out, &biz.Error{Code: biz.CodeInvalid, Message: "Invalid reviewed terminology"}
	}
	for _, draft := range proposals(terms) {
		if err := draft.Validate(); err != nil {
			return out, err
		}
	}
	err := s.repository.WithinExtraction(ctx, actor.ID, func(w ExtractionWriter) error {
		archived, err := w.LockProject(ctx, projectID)
		if err != nil {
			return err
		}
		if archived {
			return &biz.Error{Code: biz.CodeConflict, Message: "Project is archived"}
		}
		base, err := w.ExtractionBase(ctx, projectID)
		if err != nil {
			return err
		}
		if base.ID != baseID {
			return &biz.Error{Code: biz.CodeInvalid, Message: "Term bank does not belong to this project"}
		}
		writer, err := w.Terms(ctx, baseID)
		if err != nil {
			return err
		}
		merged, err := terminology.Merge(ctx, writer, proposals(terms), projectID)
		if err != nil {
			return err
		}
		out.Added = AddedTerms{Count: len(merged.Added), Terms: merged.Added}
		out.Existed, out.Conflicts = merged.Existed, merged.Conflicts
		return nil
	})
	return out, err
}

type validatedTerms struct {
	Proposals []ProposedTerm
	Existed   int
	Filtered  int
}

// ValidateProposedTerms returns only new terminology. Semantic identity comes from the model's
// reference to a supplied source; code checks that reference without guessing from spelling.
// Earlier chapter candidates prevent repeats in this batch without becoming approved standards.
func ValidateProposedTerms(values []ProposedTerm, input TermExtractionInput) (validatedTerms, error) {
	out := validatedTerms{Proposals: []ProposedTerm{}}
	if len(values) > MaxProposedTerms {
		return out, fmt.Errorf("too many extracted terms")
	}
	for _, term := range values {
		if strings.TrimSpace(term.Source) == "" {
			return out, fmt.Errorf("invalid term output structure")
		}
	}
	seen := map[string]bool{}
	known := make(map[string]bool, len(input.ContextTerms)+len(input.Existing.Terms))
	for _, term := range input.ContextTerms {
		known[term.Source] = true
	}
	for _, term := range input.Existing.Terms {
		known[term.Source] = true
	}
	for _, term := range values {
		if !slices.ContainsFunc(input.Pairs, func(pair TermPair) bool {
			return strings.Contains(pair.Source, term.Source)
		}) {
			out.Filtered++
			continue
		}
		// An exact known source cannot be reopened by a different translation.
		// Extraction never edits an existing term or candidate.
		if known[term.Source] {
			out.Existed++
			continue
		}
		draft := terminology.Draft{Source: term.Source, Target: term.Target, Tip: term.Tip, Type: term.Type}
		if strings.TrimSpace(term.Target) == "" || draft.Validate() != nil || seen[term.Source] {
			out.Filtered++
			continue
		}
		seen[term.Source] = true
		out.Proposals = append(out.Proposals, term)
	}
	return out, nil
}

// proposals adapts model output to the terminology domain's own draft type.
func proposals(values []ProposedTerm) []terminology.Draft {
	out := make([]terminology.Draft, 0, len(values))
	for _, term := range values {
		out = append(out, terminology.Draft{Source: term.Source, Target: term.Target, Tip: term.Tip, Type: term.Type})
	}
	return out
}
