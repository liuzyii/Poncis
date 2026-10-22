package automation

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/terminology"
)

type extractionModel func(context.Context, TermExtractionInput) ([]ProposedTerm, ModelMetadata, error)

func (f extractionModel) ExtractTerms(ctx context.Context, in TermExtractionInput) ([]ProposedTerm, ModelMetadata, error) {
	return f(ctx, in)
}

// applyFixture implements only the ports reviewed terminology saving uses: one shared transaction,
// the chapter's own bank read and a bound terminology writer. It never contacts a model.
type applyFixture struct {
	t        *testing.T
	base     terminology.Base
	terms    []TermReference
	depth    int
	writes   int
	touches  int
	archived bool
}

func (f *applyFixture) WithinExtraction(_ context.Context, actor int64, run func(ExtractionWriter) error) error {
	if actor != 9 {
		f.t.Fatal("extraction lost its server actor", actor)
	}
	f.depth++
	defer func() { f.depth-- }()
	return run(f)
}
func (f *applyFixture) ExtractionBase(_ context.Context, projectID int64) (terminology.Base, error) {
	if projectID != 2 || f.depth != 1 {
		f.t.Fatal("bank ownership was not checked inside the save transaction", projectID)
	}
	return f.base, nil
}
func (f *applyFixture) LockProject(_ context.Context, projectID int64) (bool, error) {
	if projectID != 2 || f.depth != 1 {
		f.t.Fatal("project was not locked inside the save transaction", projectID)
	}
	return f.archived, nil
}
func (f *applyFixture) Terms(_ context.Context, id int64) (terminology.Writer, error) {
	if id != f.base.ID || f.depth != 1 {
		f.t.Fatal("term merge lost its shared transaction or bank", id)
	}
	return applyBank{fixture: f}, nil
}

type applyBank struct {
	terminology.Writer
	fixture *applyFixture
}

func (b applyBank) All(context.Context) ([]terminology.Term, error) {
	terms := make([]terminology.Term, len(b.fixture.terms))
	for i, term := range b.fixture.terms {
		terms[i] = terminology.Term{ID: int64(i + 1), Source: term.Source, Target: term.Target, Tip: term.Tip, Type: term.Type}
	}
	return terms, nil
}
func (b applyBank) SourceProjectName(_ context.Context, id int64) (string, error) {
	if b.fixture.depth != 1 || id != 2 {
		b.fixture.t.Fatal("term provenance lost its chapter", id)
	}
	return "chapter two", nil
}
func (b applyBank) Add(_ context.Context, draft terminology.Draft, creator, sourceProjectName string) (terminology.Term, error) {
	if b.fixture.depth != 1 || creator != "AI" || sourceProjectName != "chapter two" {
		b.fixture.t.Fatal("term write left the merge transaction or lost automatic attribution")
	}
	b.fixture.writes++
	b.fixture.terms = append(b.fixture.terms, TermReference{Source: draft.Source, Target: draft.Target, Tip: draft.Tip, Type: draft.Type})
	return terminology.Term{ID: int64(len(b.fixture.terms)), TermBaseID: b.fixture.base.ID, Source: draft.Source, Target: draft.Target, Tip: draft.Tip, Type: draft.Type, CreatorName: creator, SourceProjectName: sourceProjectName}, nil
}
func (b applyBank) Touch(context.Context) error {
	b.fixture.touches++
	return nil
}

func termFixture(t *testing.T) *applyFixture {
	t.Helper()
	return &applyFixture{t: t, base: terminology.Base{ID: 5, ProjectSetID: 8, Version: 7}}
}

func frozenService(model TermExtractor) *TermTaskService {
	return &TermTaskService{extractor: model}
}

func TestTermExtractionFailureReasonsKeepFormalTermsUntouched(t *testing.T) {
	for _, row := range []struct {
		name, reason string
		configured   bool
		cause        error
		oversized    bool
	}{
		{name: "not_configured", reason: biz.ReasonTermExtractionNotConfigured},
		{name: "timeout", reason: biz.ReasonTermExtractionTimedOut, configured: true, cause: context.DeadlineExceeded},
		{name: "provider_failure", reason: biz.ReasonTermExtractionFailed, configured: true, cause: errors.New("provider transport failed")},
		{name: "invalid_provider_output", reason: biz.ReasonTermExtractionInvalidResult, configured: true, cause: fmt.Errorf("decode: %w", ErrInvalidModelOutput)},
		{name: "invalid_result", reason: biz.ReasonTermExtractionInvalidResult, configured: true, oversized: true},
	} {
		t.Run(row.name, func(t *testing.T) {
			var model TermExtractor
			if row.configured {
				model = extractionModel(func(context.Context, TermExtractionInput) ([]ProposedTerm, ModelMetadata, error) {
					if row.oversized {
						return make([]ProposedTerm, 51), ModelMetadata{}, nil
					}
					return nil, ModelMetadata{}, row.cause
				})
			}
			result, err := frozenService(model).extractFrozen(context.Background(), TermExtractionInput{
				ProjectID: 2,
				Pairs:     []TermPair{{Source: "Tokyo", Target: "东京"}},
				Existing:  TermBankSnapshot{BaseID: 5},
			})
			var failure *biz.Error
			if !errors.As(err, &failure) || failure.Code != biz.CodeUnavailable || failure.Reason != row.reason || result.Added.Count != 0 || result.Proposals == nil {
				t.Fatal("failure lost its public reason or proposed formal terms", result, err)
			}
		})
	}
}

func TestTermTaskFrozenExecutionKeepsEvidenceAndGeneratedTranslation(t *testing.T) {
	input := TermExtractionInput{
		ProjectID: 2, SourceLanguage: "ja", TargetLanguage: "zh-CN",
		Pairs:        []TermPair{{Source: "Tokyo"}, {Source: "Kyoto", Target: "京都旧译", Proof: "京都校对"}},
		Existing:     TermBankSnapshot{BaseID: 5},
		ContextTerms: []ProposedTerm{{Source: "Osaka", Target: "大阪", Tip: "较早话的候选", Type: 2}},
	}
	before := cloneTermTaskInput(input)
	service := frozenService(extractionModel(func(_ context.Context, captured TermExtractionInput) ([]ProposedTerm, ModelMetadata, error) {
		if !reflect.DeepEqual(captured, before) {
			t.Fatal("frozen originals, translations, proof or terminology context was lost", captured)
		}
		captured.Pairs[0].Source = "changed original"
		captured.Pairs[1].Proof = "changed proof"
		captured.ContextTerms[0].Tip = "changed description"
		return []ProposedTerm{{Source: "Tokyo", Target: "东京", Type: 2}}, ModelMetadata{}, nil
	}))
	result, err := service.extractFrozen(context.Background(), input)
	if err != nil || len(result.Proposals) != 1 || result.Proposals[0].Source != "Tokyo" || result.Proposals[0].Target != "东京" ||
		!reflect.DeepEqual(input, before) || len(result.Conflicts) != 0 || len(result.UnconfirmedSources) != 0 || result.Added.Count != 0 {
		t.Fatal("source-only translation was removed, extraction wrote formal terms or mutated frozen evidence", result, err, input)
	}
}

func TestExtractedTermSourceEvidenceAndLimits(t *testing.T) {
	input := TermExtractionInput{Pairs: []TermPair{{Source: "Tokyo and Kyoto", Target: "旧译", Proof: "校对"}}}
	result, err := ValidateProposedTerms([]ProposedTerm{
		{Source: "Tokyo", Target: "东京", Type: 2},
		{Source: "Tokyo", Target: "另一译法", Tip: "重复候选", Type: 2},
		{Source: "Kyoto", Target: "京都", Type: 2},
		{Source: "tokyo", Target: "东京", Type: 2},
		{Source: "Unknown", Target: "未知", Type: 999},
	}, input)
	if err != nil || result.Filtered != 3 || len(result.Proposals) != 2 || result.Proposals[0].Target != "东京" || result.Proposals[1].Target != "京都" {
		t.Fatal("source evidence, exact dedup or generated translations changed", result, err)
	}
	boundary := ProposedTerm{Source: strings.Repeat("𠮷", 40), Target: strings.Repeat("译", 40), Tip: strings.Repeat("🙂", 140), Type: 999}
	boundaryInput := TermExtractionInput{Pairs: []TermPair{{Source: boundary.Source + "!"}}}
	if got, err := ValidateProposedTerms([]ProposedTerm{boundary}, boundaryInput); err != nil || !reflect.DeepEqual(got.Proposals, []ProposedTerm{boundary}) {
		t.Fatal("Unicode character limits rejected a valid candidate", got, err)
	}
	for _, row := range []struct {
		name   string
		change func(*ProposedTerm)
	}{
		{"source limit", func(term *ProposedTerm) { term.Source += "𠮷" }},
		{"target limit", func(term *ProposedTerm) { term.Target += "译" }},
		{"tip limit", func(term *ProposedTerm) { term.Tip += "🙂" }},
		{"empty target", func(term *ProposedTerm) { term.Target = "" }},
		{"whitespace target", func(term *ProposedTerm) { term.Target = " \n" }},
		{"unknown type", func(term *ProposedTerm) { term.Type = 0 }},
	} {
		t.Run(row.name, func(t *testing.T) {
			value := boundary
			row.change(&value)
			got, err := ValidateProposedTerms([]ProposedTerm{value}, TermExtractionInput{Pairs: []TermPair{{Source: value.Source}}})
			if err != nil || len(got.Proposals) != 0 || got.Filtered != 1 {
				t.Fatal("invalid candidate survived validation", got, err)
			}
		})
	}
	for _, invalid := range [][]ProposedTerm{make([]ProposedTerm, 51), {{Source: " ", Target: "东京"}}} {
		if _, err := ValidateProposedTerms(invalid, input); err == nil {
			t.Fatal("malformed extraction envelope was accepted")
		}
	}
	fifty := make([]ProposedTerm, 50)
	fiftyInput := TermExtractionInput{}
	for index := range fifty {
		fifty[index] = ProposedTerm{Source: fmt.Sprintf("term %d", index), Target: "译名", Type: 999}
		fiftyInput.Pairs = append(fiftyInput.Pairs, TermPair{Source: fifty[index].Source})
	}
	if got, err := ValidateProposedTerms(fifty, fiftyInput); err != nil || len(got.Proposals) != 50 {
		t.Fatal("50 valid candidates exceeded the output limit", got, err)
	}
}

func TestTermExtractionExcludesAllKnownTermsWithoutChangingReferences(t *testing.T) {
	input := TermExtractionInput{
		Pairs: []TermPair{{Source: "Tokyo トーキョー Osaka 大阪 Kyoto 京 KyotoNew"}},
		Existing: TermBankSnapshot{BaseID: 5, Terms: []TermReference{
			{Source: "Tokyo", Target: "人工标准", Tip: "保留说明", Type: 2},
			{Source: "Osaka", Target: "", Type: 2},
		}},
		ContextTerms: []ProposedTerm{
			{Source: "Kyoto", Target: "京都", Tip: "早先未确认", Type: 2},
			{Source: "Kyoto", Target: "京都市", Tip: "不同说明", Type: 2},
		},
	}
	before := cloneTermTaskInput(input)
	values := []ProposedTerm{
		{Source: "Tokyo", Target: "不同译法", Type: 2},
		{Source: "Osaka", Target: "大阪", Type: 2},
		{Source: "Kyoto", Target: "另一个译名", Type: 2},
		{Source: "KyotoNew", Target: "新京都", Type: 2},
	}
	result, err := ValidateProposedTerms(values, input)
	if err != nil || result.Existed != 3 || result.Filtered != 0 || len(result.Proposals) != 1 || result.Proposals[0].Source != "KyotoNew" || !reflect.DeepEqual(input, before) {
		t.Fatal("known exact/semantic terms were reopened or reference text was changed", result, err, input)
	}
	model := extractionModel(func(context.Context, TermExtractionInput) ([]ProposedTerm, ModelMetadata, error) {
		return values, ModelMetadata{}, nil
	})
	extracted, err := frozenService(model).extractFrozen(context.Background(), input)
	if err != nil || extracted.Existed != result.Existed || !reflect.DeepEqual(extracted.Proposals, result.Proposals) || len(extracted.Conflicts) != 0 || len(extracted.UnconfirmedSources) != 0 {
		t.Fatal("automatic extraction emitted old-term disputes instead of new terminology", extracted, err)
	}
}

func TestExtractedTerminologyOnlyWritesAfterExplicitApply(t *testing.T) {
	fixture := termFixture(t)
	service, err := NewTermExtractionService(fixture)
	if err != nil {
		t.Fatal(err)
	}
	proposals := []ProposedTerm{{Source: "Tokyo", Target: "东京", Type: terminology.TypePlace}}
	_, err = service.ApplyTerms(context.Background(), biz.Actor{}, 2, fixture.base.ID, proposals)
	var failure *biz.Error
	if !errors.As(err, &failure) || failure.Code != biz.CodeInvalid || failure.Message != "Term author required" || fixture.writes != 0 {
		t.Fatal("reviewed terminology accepted a missing confirming author", err)
	}
	fixture.archived = true
	_, err = service.ApplyTerms(context.Background(), biz.Actor{ID: 9}, 2, fixture.base.ID, proposals)
	if !errors.As(err, &failure) || failure.Code != biz.CodeConflict || fixture.writes != 0 || fixture.touches != 0 {
		t.Fatal("reviewed terminology changed an archived project", err)
	}
	fixture.archived = false
	applied, err := service.ApplyTerms(context.Background(), biz.Actor{ID: 9}, 2, fixture.base.ID, proposals)
	if err != nil || applied.Added.Count != 1 || applied.Added.Terms[0].Type != terminology.TypePlace || fixture.writes != 1 || applied.Added.Terms[0].SourceProjectName != "chapter two" {
		t.Fatal("reviewed terminology was not explicitly saved", applied, err)
	}
	applied, err = service.ApplyTerms(context.Background(), biz.Actor{ID: 9}, 2, fixture.base.ID, proposals)
	if err != nil || applied.Added.Count != 0 || applied.Existed != 1 || fixture.writes != 1 {
		t.Fatal("reviewed terminology saved twice", applied, err)
	}
	if _, err = service.ApplyTerms(context.Background(), biz.Actor{ID: 9}, 2, 6, proposals); err == nil || fixture.writes != 1 {
		t.Fatal("reviewed terms escaped the project's shared glossary", err)
	}
}

func TestEmptyTerminologyProposalIsSuccessfulWithoutFormalWrites(t *testing.T) {
	fixture := termFixture(t)
	service, err := NewTermExtractionService(fixture)
	if err != nil {
		t.Fatal(err)
	}
	result, err := service.ApplyTerms(context.Background(), biz.Actor{ID: 9}, 2, fixture.base.ID, []ProposedTerm{})
	if err != nil || result.BaseID != fixture.base.ID || result.Proposals == nil || len(result.Proposals) != 0 || fixture.writes != 0 || fixture.touches != 0 {
		t.Fatal("empty candidate result required formal writes", result, err)
	}
}
