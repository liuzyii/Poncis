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
	if lock && f.changeWhileLock {
		f.input.Pairs[0].TranslationVersion++
	}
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
	terms := make([]terminology.Term, len(b.fixture.input.Existing.Terms))
	for i, term := range b.fixture.input.Existing.Terms {
		terms[i] = terminology.Term{ID: int64(i + 1), Source: term.Source, Target: term.Target, Tip: term.Tip}
	}
	return terms, nil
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
	return &extractionFixture{t: t, state: ExtractionState{Base: terminology.Base{ID: 5}}, input: TermExtractionInput{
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
				if !errors.As(err, &failure) || failure.Code != biz.CodeConflict || f.writes != 0 || f.caches != 0 || f.reads != 2 {
					t.Fatal("bank-lock race wrote stale terms or skipped the second input check", f, err)
				}
			} else if err != nil || len(result.Proposals) != 1 || f.writes != 0 || f.caches != 1 || f.reads != 2 || f.cachedHash != before || f.cachedHash != extractionHash(f.input) {
				t.Fatal("proposal cache wrote formal terms or changed its frozen input", result, f, err)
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

func TestTermExtractionWithoutSavedOriginalDoesNotClaimOrPay(t *testing.T) {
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
			if !errors.As(err, &failure) || failure.Code != biz.CodeInvalid || failure.Message != "No eligible saved original text" || result.Cached || fixture.claims != 0 || fixture.releases != 0 || fixture.writes != 0 || fixture.caches != 0 {
				t.Fatal("empty original text was treated as success or reached claim/model path", result, err)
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
	}, TermExtractionInput{Pairs: pairs})
	if err != nil || len(terms) != 1 || filtered != 4 {
		t.Fatal("unsupported or duplicate terms survived validation", terms, filtered, err)
	}
	for _, invalid := range [][]ProposedTerm{make([]ProposedTerm, 51), {{Source: " ", Target: "东京"}}} {
		if _, _, err := ValidateProposedTerms(invalid, TermExtractionInput{Pairs: pairs}); err == nil {
			t.Fatal("malformed term result accepted")
		}
	}
}

func TestTermExtractionInitializesEmptyBankFromOriginalWithoutTranslation(t *testing.T) {
	fixture := termFixture(t)
	fixture.input.Pairs[0].Target = ""
	fixture.input.Pairs[0].TranslationVersion = 0
	service, err := NewTermExtractionService(fixture, extractionModel(func(_ context.Context, input TermExtractionInput) ([]ProposedTerm, ModelMetadata, error) {
		if len(input.Pairs) != 1 || input.Pairs[0].Source != "Tokyo" || input.Pairs[0].Target != "" || len(input.Existing.Terms) != 0 {
			t.Fatal("untranslated original or empty glossary was lost", input)
		}
		return []ProposedTerm{{Source: "Tokyo", Target: "模型猜测译名"}}, ModelMetadata{}, nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	result, err := service.ExtractTerms(context.Background(), biz.Actor{ID: 9}, 2, ExtractTermsArguments{TargetID: 3})
	if err != nil || len(result.Proposals) != 1 || result.Proposals[0].Source != "Tokyo" || result.Proposals[0].Target != "" || fixture.writes != 0 || fixture.caches != 1 {
		t.Fatal("source-only initial extraction failed or invented a translation", result, err)
	}
	fixture.state = ExtractionState{Hash: fixture.cachedHash, Result: &result}
	cached, err := service.ExtractTerms(context.Background(), biz.Actor{ID: 9}, 2, ExtractTermsArguments{TargetID: 3})
	if err != nil || !cached.Cached || fixture.claims != 1 || fixture.writes != 0 {
		t.Fatal("source-only extraction did not reuse its completed cache", cached, err)
	}
}

func TestExtractedTermSourceEvidenceAndExistingGlossaryAreAuthoritative(t *testing.T) {
	input := TermExtractionInput{
		Pairs:    []TermPair{{Source: "Tokyo and Kyoto", Target: "东京与京都"}, {Source: "Osaka", Target: ""}},
		Existing: TermBankSnapshot{Terms: []TermReference{{Source: "Tokyo", Target: "东京都"}, {Source: "Osaka", Target: ""}}},
	}
	terms, filtered, err := ValidateProposedTerms([]ProposedTerm{
		{Source: "Tokyo", Target: "东京"},
		{Source: "Kyoto", Target: "京都"},
		{Source: "Osaka", Target: "大阪"},
		{Source: "Tokyo and Kyoto", Target: "无证据猜测"},
		{Source: "Unknown", Target: ""},
		{Source: "Kyoto", Target: ""},
	}, input)
	if err != nil || filtered != 2 || len(terms) != 4 || terms[0].Target != "东京都" || terms[1].Target != "京都" || terms[2].Target != "" || terms[3].Target != "" {
		t.Fatal("source evidence, optional translation or canonical glossary changed", terms, filtered, err)
	}
	fixture := termFixture(t)
	fixture.input.Existing.Terms = []TermReference{{Source: "Tokyo", Target: "东京都", Tip: "人工译名"}}
	service, err := NewTermExtractionService(fixture, extractionModel(func(context.Context, TermExtractionInput) ([]ProposedTerm, ModelMetadata, error) {
		return []ProposedTerm{{Source: "Tokyo", Target: "东京"}}, ModelMetadata{}, nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	result, err := service.ExtractTerms(context.Background(), biz.Actor{ID: 9}, 2, ExtractTermsArguments{TargetID: 3})
	if err != nil || result.Existed != 1 || result.Added.Count != 0 || len(result.Conflicts) != 0 || fixture.writes != 0 || fixture.input.Existing.Terms[0].Target != "东京都" {
		t.Fatal("model result changed or conflicted with the authoritative glossary", result, err)
	}
}

func TestExtractionCacheTracksSavedOriginalAndOptionalTranslation(t *testing.T) {
	fixture := termFixture(t)
	baseline := extractionHash(fixture.input)
	fixture.input.Pairs[0].SourceTextVersion++
	if extractionHash(fixture.input) == baseline {
		t.Fatal("changed original reused extraction cache")
	}
	fixture.input.Pairs[0].SourceTextVersion--
	fixture.input.Pairs[0].Target = ""
	fixture.input.Pairs[0].TranslationVersion = 0
	if extractionHash(fixture.input) == baseline {
		t.Fatal("removed optional translation reused extraction cache")
	}
}

func TestExtractedTerminologyOnlyWritesAfterExplicitApply(t *testing.T) {
	fixture := termFixture(t)
	service, err := NewTermExtractionService(fixture, extractionModel(func(context.Context, TermExtractionInput) ([]ProposedTerm, ModelMetadata, error) {
		return []ProposedTerm{{Source: "Tokyo", Target: "东京"}}, ModelMetadata{}, nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	result, err := service.ExtractTerms(context.Background(), biz.Actor{ID: 9}, 2, ExtractTermsArguments{TargetID: 3})
	if err != nil || result.BaseID != 5 || len(result.Proposals) != 1 || result.Added.Count != 0 || fixture.writes != 0 || len(fixture.input.Existing.Terms) != 0 {
		t.Fatal("extraction wrote formal terms before explicit save", result, fixture.writes, err)
	}
	applied, err := service.ApplyTerms(context.Background(), biz.Actor{ID: 9}, 2, result.BaseID, result.Proposals)
	if err != nil || applied.Added.Count != 1 || fixture.writes != 1 {
		t.Fatal("reviewed terminology was not explicitly saved", applied, err)
	}
	applied, err = service.ApplyTerms(context.Background(), biz.Actor{ID: 9}, 2, result.BaseID, result.Proposals)
	if err != nil || applied.Added.Count != 0 || applied.Existed != 1 || fixture.writes != 1 {
		t.Fatal("reviewed terminology saved twice", applied, err)
	}
	if _, err = service.ApplyTerms(context.Background(), biz.Actor{ID: 9}, 2, 6, result.Proposals); err == nil || fixture.writes != 1 {
		t.Fatal("reviewed terms escaped the project's shared glossary", err)
	}
}

func TestEmptyTerminologyProposalIsSuccessfulWithoutFormalWrites(t *testing.T) {
	fixture := termFixture(t)
	service, err := NewTermExtractionService(fixture, extractionModel(func(context.Context, TermExtractionInput) ([]ProposedTerm, ModelMetadata, error) {
		return []ProposedTerm{}, ModelMetadata{}, nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	result, err := service.ExtractTerms(context.Background(), biz.Actor{ID: 9}, 2, ExtractTermsArguments{TargetID: 3})
	if err != nil || result.BaseID != 5 || result.Proposals == nil || len(result.Proposals) != 0 || fixture.caches != 1 || fixture.writes != 0 {
		t.Fatal("empty candidate result required formal writes", result, err)
	}
}
