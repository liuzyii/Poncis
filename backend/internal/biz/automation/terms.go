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

// ExtractTerms reads the saved originals and returns reviewed proposals without writing terms.
// The claim token makes a concurrent request fail
// instead of paying twice, the input hash makes changed text fail instead of writing terminology
// that no longer matches, and the model call runs outside any transaction.
func (s *TermExtractionService) ExtractTerms(ctx context.Context, actor biz.Actor, projectID int64, in ExtractTermsArguments) (TermExtractionResult, error) {
	out := TermExtractionResult{Proposals: []ProposedTerm{}, Added: AddedTerms{Terms: []terminology.Term{}}, Conflicts: []terminology.Conflict{}}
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
			return &biz.Error{Code: biz.CodeInvalid, Reason: biz.ReasonNoSavedOriginalText, Message: "No eligible saved original text"}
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
	valid, filtered, err := ValidateProposedTerms(proposed, input)
	if err != nil {
		return out, &biz.Error{Code: biz.CodeUnavailable, Message: "Invalid term extraction result; nothing was written", Cause: err}
	}
	out.Filtered = filtered
	err = s.repository.WithinExtraction(ctx, actor.ID, func(w ExtractionWriter) error {
		// The original text, optional translations and bank may have moved while the model ran.
		now, err := w.TermInput(ctx, projectID, in.TargetID, true)
		if err != nil {
			return err
		}
		if now.Existing.BaseID == 0 {
			return &biz.Error{Code: biz.CodeConflict, Message: "Term bank is not available"}
		}
		if extractionHash(now) != extractionHash(input) {
			return &biz.Error{Code: biz.CodeConflict, Message: "Original text, translations or terms changed during extraction"}
		}
		out.BaseID, out.Proposals = now.Existing.BaseID, valid
		for _, term := range valid {
			if slices.ContainsFunc(now.Existing.Terms, func(current TermReference) bool { return current.Source == term.Source }) {
				out.Existed++
			}
		}
		// Only proposals and the workflow cache are written; the formal term bank is untouched.
		return w.CacheExtraction(ctx, projectID, token, extractionHash(now), out)
	})
	if err != nil {
		return TermExtractionResult{}, err
	}
	return out, nil
}

// ApplyTerms explicitly saves reviewed proposals in the chapter's own shared glossary.
func (s *TermExtractionService) ApplyTerms(ctx context.Context, actor biz.Actor, projectID, baseID int64, terms []ProposedTerm) (TermExtractionResult, error) {
	out := TermExtractionResult{BaseID: baseID, Proposals: terms, Added: AddedTerms{Terms: []terminology.Term{}}, Conflicts: []terminology.Conflict{}}
	if baseID <= 0 || len(terms) > 50 {
		return out, &biz.Error{Code: biz.CodeInvalid, Message: "Invalid reviewed terminology"}
	}
	for _, draft := range proposals(terms) {
		if err := draft.Validate(); err != nil {
			return out, err
		}
	}
	err := s.repository.WithinExtraction(ctx, actor.ID, func(w ExtractionWriter) error {
		state, err := w.ExtractionState(ctx, projectID, 0)
		if err != nil {
			return err
		}
		if state.Base.ID != baseID {
			return &biz.Error{Code: biz.CodeInvalid, Message: "Term bank does not belong to this project"}
		}
		writer, err := w.Terms(ctx, baseID)
		if err != nil {
			return err
		}
		merged, err := terminology.Merge(ctx, writer, proposals(terms))
		if err != nil {
			return err
		}
		out.Added = AddedTerms{Count: len(merged.Added), Terms: merged.Added}
		out.Existed, out.Conflicts = merged.Existed, merged.Conflicts
		return nil
	})
	return out, err
}

// extractionHash is the cache key: identical input and identical existing terms reuse a result.
func extractionHash(input TermExtractionInput) string {
	// Changing eligibility and translation evidence invalidates the earlier selected-pair cache.
	raw, _ := json.Marshal(struct {
		Policy string
		Input  TermExtractionInput
	}{Policy: "saved-original-optional-translation-draft-v3", Input: input})
	hash := sha256.Sum256(raw)
	return hex.EncodeToString(hash[:])
}

// ValidateProposedTerms keeps source terms evidenced by the saved originals. Existing glossary
// entries remain authoritative; an unsupported new translation becomes blank instead of losing
// the discovered source term. It reports how many source proposals were filtered out.
func ValidateProposedTerms(values []ProposedTerm, input TermExtractionInput) ([]ProposedTerm, int, error) {
	if len(values) > 50 {
		return nil, 0, fmt.Errorf("too many extracted terms")
	}
	for _, term := range values {
		if strings.TrimSpace(term.Source) == "" {
			return nil, 0, fmt.Errorf("invalid term output structure")
		}
	}
	kept := []ProposedTerm{}
	filtered := 0
	seen := map[string]bool{}
	existing := make(map[string]TermReference, len(input.Existing.Terms))
	for _, term := range input.Existing.Terms {
		existing[term.Source] = term
	}
	for _, term := range values {
		if strings.TrimSpace(term.Target) == "" {
			term.Target = ""
		}
		if current, found := existing[term.Source]; found {
			term.Target = current.Target
		} else if term.Target != "" && !slices.ContainsFunc(input.Pairs, func(pair TermPair) bool {
			return strings.Contains(pair.Source, term.Source) && strings.Contains(pair.Target, term.Target)
		}) {
			term.Target = ""
		}
		draft := terminology.Draft{Source: term.Source, Target: term.Target, Tip: term.Tip}
		if draft.Validate() != nil || seen[term.Source] || !slices.ContainsFunc(input.Pairs, func(pair TermPair) bool {
			return strings.Contains(pair.Source, term.Source)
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
