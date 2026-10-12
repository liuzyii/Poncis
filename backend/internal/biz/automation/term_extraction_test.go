package automation

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/terminology"
)

type extractionModel func(context.Context, TermExtractionInput) ([]ProposedTerm, ModelMetadata, error)

func (f extractionModel) ExtractTerms(ctx context.Context, in TermExtractionInput) ([]ProposedTerm, ModelMetadata, error) {
	return f(ctx, in)
}

// This repository deliberately implements only the synchronous extraction ports, without queue,
// page, asset, editing or worker methods.
type extractionFixture struct {
	input           TermExtractionInput
	state           ExtractionState
	depth           int
	claims          int
	releases        int
	writes          int
	caches          int
	reads           int
	changeWhileLock bool
	cachedHash      string
	languageErr     error
	t               *testing.T
}

func (f *extractionFixture) WithinExtraction(_ context.Context, actor int64, run func(ExtractionWriter) error) error {
	if actor != 9 {
		f.t.Fatal("extraction lost its server actor", actor)
	}
	f.depth++
	defer func() { f.depth-- }()
	return run(f)
}
func (f *extractionFixture) ReleaseExtraction(ctx context.Context, projectID int64, token string) error {
	f.releases++
	deadline, bounded := ctx.Deadline()
	if projectID != 2 || token != "claim" || ctx.Err() != nil || !bounded || deadline.After(time.Now().Add(5*time.Second)) {
		f.t.Fatal("claim release lost its token or bounded independent context", projectID, token, ctx.Err())
	}
	return nil
}
func (f *extractionFixture) ExtractionState(context.Context, int64, int64) (ExtractionState, error) {
	return f.state, nil
}
func (f *extractionFixture) LanguagePair(context.Context, int64, int64) (LanguagePair, error) {
	return LanguagePair{ProjectID: 2, Source: "ja", Target: "zh-CN"}, f.languageErr
}
func (f *extractionFixture) TermInput(_ context.Context, _, _ int64, lock bool) (TermExtractionInput, error) {
	f.reads++
	if lock && f.depth != 1 {
		f.t.Fatal("version check moved outside its transaction")
	}
	input := f.input
	input.Pairs = slices.Clone(f.input.Pairs)
	input.Existing.Terms = slices.Clone(f.input.Existing.Terms)
	return input, nil
}
func (f *extractionFixture) ClaimExtraction(context.Context, int64) (string, error) {
	f.claims++
	return "claim", nil
}
func (f *extractionFixture) Terms(_ context.Context, id int64) (terminology.Writer, error) {
	if id != f.input.Existing.BaseID || f.depth != 1 {
		f.t.Fatal("term merge lost its shared transaction or bank", id)
	}
	if f.changeWhileLock {
		// A concurrent edit may commit while the selected terms' bank lock is acquired.
		f.input.Pairs[0].TranslationVersion++
	}
	return extractionBank{fixture: f}, nil
}
func (f *extractionFixture) CacheExtraction(_ context.Context, projectID int64, token, hash string, _ TermExtractionResult) error {
	if projectID != 2 || token != "claim" || f.depth != 1 {
		f.t.Fatal("cache completion lost its own claim or merge transaction", projectID, token)
	}
	f.caches++
	f.cachedHash = hash
	return nil
}

type extractionBank struct {
	terminology.Writer
	fixture *extractionFixture
}

func (b extractionBank) All(context.Context) ([]terminology.Term, error) {
	return []terminology.Term{}, nil
}
func (b extractionBank) Add(_ context.Context, draft terminology.Draft, origin int, editor string) (terminology.Term, error) {
	if b.fixture.depth != 1 || origin != 1 || editor != "AI" {
		b.fixture.t.Fatal("term write left the merge transaction or lost automatic attribution")
	}
	b.fixture.writes++
	b.fixture.input.Existing.Terms = append(b.fixture.input.Existing.Terms, TermReference{Source: draft.Source, Target: draft.Target, Tip: draft.Tip})
	return terminology.Term{ID: 1, TermBaseID: b.fixture.input.Existing.BaseID, Source: draft.Source, Target: draft.Target}, nil
}
func (b extractionBank) Touch(context.Context) error {
	b.fixture.input.Existing.Version++
	return nil
}

func termFixture(t *testing.T) *extractionFixture {
	t.Helper()
	return &extractionFixture{t: t, input: TermExtractionInput{
		ProjectID: 2, TargetID: 3,
		Pairs:    []TermPair{{SourceID: 4, SourceTextVersion: 1, TranslationVersion: 1, Source: "Tokyo", Target: "东京"}},
		Existing: TermBankSnapshot{BaseID: 5, Version: 7},
	}}
}

func TestIndependentTermExtractionKeepsUnpaidCacheReuse(t *testing.T) {
	f := termFixture(t)
	f.state = ExtractionState{Hash: extractionHash(f.input), Result: &TermExtractionResult{Existed: 2}}
	service, err := NewTermExtractionService(f, nil)
	if err != nil {
		t.Fatal(err)
	}
	result, err := service.ExtractTerms(context.Background(), biz.Actor{ID: 9}, 2, ExtractTermsArguments{TargetID: 3})
	if err != nil || !result.Cached || result.Existed != 2 || f.claims != 0 || f.releases != 0 || f.writes != 0 || f.caches != 0 {
		t.Fatal("identical cached input required a model or claim", result, f, err)
	}
}

func TestIndependentTermExtractionKeepsVersionChecksAndAtomicCache(t *testing.T) {
	for _, changed := range []bool{false, true} {
		name := "unchanged"
		if changed {
			name = "text_changed_while_bank_locking"
		}
		t.Run(name, func(t *testing.T) {
			f := termFixture(t)
			f.changeWhileLock = changed
			before := extractionHash(f.input)
			service, err := NewTermExtractionService(f, extractionModel(func(ctx context.Context, input TermExtractionInput) ([]ProposedTerm, ModelMetadata, error) {
				deadline, bounded := ctx.Deadline()
				if f.depth != 0 || f.claims != 1 || !bounded || deadline.After(time.Now().Add(50*time.Second)) || extractionHash(input) != before {
					t.Fatal("model call lost frozen input, claim or 50-second independent execution")
				}
				return []ProposedTerm{{Source: "Tokyo", Target: "东京"}}, ModelMetadata{}, nil
			}))
			if err != nil {
				t.Fatal(err)
			}
			result, err := service.ExtractTerms(context.Background(), biz.Actor{ID: 9}, 2, ExtractTermsArguments{TargetID: 3})
			if f.claims != 1 || f.releases != 1 {
				t.Fatal("extraction did not release its own claim", f, err)
			}
			if changed {
				var failure *biz.Error
				if !errors.As(err, &failure) || failure.Code != biz.CodeConflict || f.writes != 0 || f.caches != 0 || f.reads != 3 {
					t.Fatal("bank-lock race wrote stale terms or skipped the second input check", f, err)
				}
			} else if err != nil || result.Added.Count != 1 || f.writes != 1 || f.caches != 1 || f.reads != 4 || f.cachedHash == before || f.cachedHash != extractionHash(f.input) {
				t.Fatal("term write and updated-input cache no longer complete together", result, f, err)
			}
		})
	}
}

func TestIndependentTermExtractionReleasesClaimAfterModelCancellation(t *testing.T) {
	f := termFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	service, err := NewTermExtractionService(f, extractionModel(func(context.Context, TermExtractionInput) ([]ProposedTerm, ModelMetadata, error) {
		cancel()
		return nil, ModelMetadata{}, context.Canceled
	}))
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.ExtractTerms(ctx, biz.Actor{ID: 9}, 2, ExtractTermsArguments{TargetID: 3})
	if !errors.Is(err, context.Canceled) || f.releases != 1 || f.writes != 0 || f.caches != 0 {
		t.Fatal("cancelled inference retained its claim or wrote terms", f, err)
	}
}

func TestTermExtractionWithNoSelectedTextDoesNotClaimOrPay(t *testing.T) {
	for _, cached := range []bool{false, true} {
		t.Run(fmt.Sprintf("cached=%t", cached), func(t *testing.T) {
			fixture := termFixture(t)
			fixture.input.Pairs = nil
			if cached {
				fixture.state = ExtractionState{Hash: extractionHash(fixture.input), Result: &TermExtractionResult{Existed: 1}}
			}
			service, err := NewTermExtractionService(fixture, nil)
			if err != nil {
				t.Fatal(err)
			}
			result, err := service.ExtractTerms(context.Background(), biz.Actor{ID: 9}, 2, ExtractTermsArguments{TargetID: 3})
			var failure *biz.Error
			if !errors.As(err, &failure) || failure.Code != biz.CodeInvalid || failure.Message != "No eligible selected source/translation pairs" || result.Cached || fixture.claims != 0 || fixture.releases != 0 || fixture.writes != 0 || fixture.caches != 0 {
				t.Fatal("empty selected text was treated as success or reached claim/model path", result, err)
			}
		})
	}
	fixture := termFixture(t)
	fixture.languageErr = &biz.Error{Code: biz.CodeNotFound, Message: "target belongs to another project"}
	service, err := NewTermExtractionService(fixture, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.ExtractTerms(context.Background(), biz.Actor{ID: 9}, 2, ExtractTermsArguments{TargetID: 4}); !errors.Is(err, fixture.languageErr) || fixture.claims != 0 {
		t.Fatal("foreign target was not rejected before claim")
	}
}

func TestExtractedTermsRequireEvidenceWithinTheSamePair(t *testing.T) {
	pairs := []TermPair{{Source: "Tokyo", Target: "东京"}, {Source: "Kyoto", Target: "京都"}}
	terms, filtered, err := ValidateProposedTerms([]ProposedTerm{
		{Source: "Tokyo", Target: "东京"},
		{Source: "Tokyo", Target: "东京", Tip: "重复"},
		{Source: "Tokyo", Target: "京都"},
		{Source: "Unknown", Target: "东京"},
		{Source: strings.Repeat("a", 100001), Target: "东京"},
	}, pairs)
	if err != nil || len(terms) != 1 || filtered != 4 {
		t.Fatal("unsupported or duplicate terms survived validation", terms, filtered, err)
	}
	for _, invalid := range [][]ProposedTerm{make([]ProposedTerm, 51), {{Source: " ", Target: "东京"}}} {
		if _, _, err := ValidateProposedTerms(invalid, pairs); err == nil {
			t.Fatal("malformed term result accepted")
		}
	}
}
