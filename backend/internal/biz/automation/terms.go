package automation

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/terminology"
)

// ExtractionWriter contains the reads and commands used by synchronous terminology extraction.
// Its terminology writer shares the transaction that checks the captured input and saves the cache.
type ExtractionWriter interface {
	ExtractionState(context.Context, int64, int64) (ExtractionState, error)
	LanguagePair(context.Context, int64, int64) (LanguagePair, error)
	TermInput(context.Context, int64, int64, bool) (TermExtractionInput, error)
	ClaimExtraction(context.Context, int64) (string, error)
	Terms(context.Context, int64) (terminology.Writer, error)
	CacheExtraction(context.Context, int64, string, string, TermExtractionResult) error
}

type TermExtractionRepository interface {
	WithinExtraction(context.Context, int64, func(ExtractionWriter) error) error
	ReleaseExtraction(context.Context, int64, string) error
}

type TermExtractionService struct {
	repository TermExtractionRepository
	extractor  TermExtractor
}

func NewTermExtractionService(repository TermExtractionRepository, extractor TermExtractor) (*TermExtractionService, error) {
	if repository == nil {
		return nil, errors.New("term extraction service requires a repository")
	}
	return &TermExtractionService{repository: repository, extractor: extractor}, nil
}

// ExtractTerms reads the selected translations of a chapter, asks the model for terminology and
// merges the answer into the work's own bank. The claim token makes a concurrent request fail
// instead of paying twice, the input hash makes changed text fail instead of writing terminology
// that no longer matches, and the model call runs outside any transaction.
func (s *TermExtractionService) ExtractTerms(ctx context.Context, actor biz.Actor, projectID int64, in ExtractTermsArguments) (TermExtractionResult, error) {
	out := TermExtractionResult{Added: AddedTerms{Terms: []terminology.Term{}}, Conflicts: []terminology.Conflict{}}
	if in.TargetID <= 0 {
		return out, &biz.Error{Code: biz.CodeInvalid, Message: "target_id required"}
	}
	var input TermExtractionInput
	token := ""
	err := s.repository.WithinExtraction(ctx, actor.ID, func(w ExtractionWriter) error {
		state, err := w.ExtractionState(ctx, projectID, in.TargetID)
		if err != nil {
			return err
		}
		if state.Running {
			return &biz.Error{Code: biz.CodeConflict, Message: "Term extraction is already running"}
		}
		if _, err := w.LanguagePair(ctx, projectID, in.TargetID); err != nil {
			return err
		}
		if input, err = w.TermInput(ctx, projectID, in.TargetID, false); err != nil {
			return err
		}
		if len(input.Pairs) == 0 {
			return &biz.Error{Code: biz.CodeInvalid, Message: "No eligible selected source/translation pairs"}
		}
		if !in.Force && extractionHash(input) == state.Hash && state.Result != nil {
			out = *state.Result
			out.Cached = true
			return nil
		}
		if s.extractor == nil {
			return &biz.Error{Code: biz.CodeUnavailable, Message: "Term extraction model is not configured"}
		}
		token, err = w.ClaimExtraction(ctx, projectID)
		return err
	})
	if err != nil || out.Cached {
		return out, err
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		// Only the claim this call holds is released.
		_ = s.repository.ReleaseExtraction(cleanup, projectID, token)
	}()
	modelCtx, cancel := context.WithTimeout(ctx, 50*time.Second)
	defer cancel()
	proposed, _, err := s.extractor.ExtractTerms(modelCtx, input)
	if err != nil {
		return out, &biz.Error{Code: biz.CodeUnavailable, Message: "Term extraction failed; retry explicitly", Cause: err}
	}
	valid, filtered, err := ValidateProposedTerms(proposed, input.Pairs)
	if err != nil {
		return out, &biz.Error{Code: biz.CodeUnavailable, Message: "Invalid term extraction result; nothing was written", Cause: err}
	}
	out.Filtered = filtered
	err = s.repository.WithinExtraction(ctx, actor.ID, func(w ExtractionWriter) error {
		// The selected text and the bank may both have moved while the model was running.
		now, err := w.TermInput(ctx, projectID, in.TargetID, true)
		if err != nil {
			return err
		}
		if now.Existing.BaseID == 0 {
			return &biz.Error{Code: biz.CodeConflict, Message: "Term bank is not available"}
		}
		writer, err := w.Terms(ctx, now.Existing.BaseID)
		if err != nil {
			return err
		}
		locked, err := w.TermInput(ctx, projectID, in.TargetID, true)
		if err != nil {
			return err
		}
		if extractionHash(locked) != extractionHash(input) {
			return &biz.Error{Code: biz.CodeConflict, Message: "Selected text or terms changed during extraction"}
		}
		merged, err := terminology.Merge(ctx, writer, proposals(valid))
		if err != nil {
			return err
		}
		out.Added = AddedTerms{Count: len(merged.Added), Terms: merged.Added}
		out.Existed = merged.Existed
		out.Conflicts = merged.Conflicts
		after, err := w.TermInput(ctx, projectID, in.TargetID, true)
		if err != nil {
			return err
		}
		// Caching the result and releasing the claim land together, and only this token may do it.
		return w.CacheExtraction(ctx, projectID, token, extractionHash(after), out)
	})
	if err != nil {
		return TermExtractionResult{}, err
	}
	return out, nil
}

// extractionHash is the cache key: identical input and identical existing terms reuse a result.
func extractionHash(input TermExtractionInput) string {
	raw, _ := json.Marshal(input)
	hash := sha256.Sum256(raw)
	return hex.EncodeToString(hash[:])
}

// ValidateProposedTerms keeps only proposals that are evidence in the text that was sent: the source
// and the target must both appear in the same pair, and the lengths and duplicates must be sane. It
// reports how many proposals were filtered out.
func ValidateProposedTerms(values []ProposedTerm, pairs []TermPair) ([]ProposedTerm, int, error) {
	if len(values) > 50 {
		return nil, 0, fmt.Errorf("too many extracted terms")
	}
	for _, term := range values {
		if strings.TrimSpace(term.Source) == "" || strings.TrimSpace(term.Target) == "" {
			return nil, 0, fmt.Errorf("invalid term output structure")
		}
	}
	kept := []ProposedTerm{}
	filtered := 0
	seen := map[string]bool{}
	for _, term := range values {
		draft := terminology.Draft{Source: term.Source, Target: term.Target, Tip: term.Tip}
		if draft.Validate() != nil || term.Source == term.Target || seen[term.Source] || !slices.ContainsFunc(pairs, func(pair TermPair) bool {
			return strings.Contains(pair.Source, term.Source) && strings.Contains(pair.Target, term.Target)
		}) {
			filtered++
			continue
		}
		seen[term.Source] = true
		kept = append(kept, term)
	}
	return kept, filtered, nil
}

// proposals adapts model output to the terminology domain's own draft type.
func proposals(values []ProposedTerm) []terminology.Draft {
	out := make([]terminology.Draft, 0, len(values))
	for _, term := range values {
		out = append(out, terminology.Draft{Source: term.Source, Target: term.Target, Tip: term.Tip})
	}
	return out
}
