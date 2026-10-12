package terminology

import (
	"context"
	"errors"
	"strings"
	"testing"

	"poncis/backend/internal/biz"
)

func TestDraftValidationCountsUnicodeAndPreservesUserText(t *testing.T) {
	for _, tc := range []struct {
		name  string
		draft Draft
		valid bool
	}{
		{"Japanese boundary", Draft{Source: strings.Repeat("語", 40), Target: "translated", Tip: strings.Repeat("註", 140)}, true},
		{"over source boundary", Draft{Source: strings.Repeat("語", 41), Target: "translated"}, false},
		{"over target boundary", Draft{Source: "語", Target: strings.Repeat("字", 41)}, false},
		{"over tip boundary", Draft{Source: "語", Target: "字", Tip: strings.Repeat("註", 141)}, false},
		{"whitespace source", Draft{Source: " \t\n", Target: "字"}, false},
		{"source-only term", Draft{Source: "語", Target: ""}, true},
		{"whitespace target", Draft{Source: "語", Target: "　"}, false},
		{"literal spaces remain", Draft{Source: " 語 ", Target: " 字 "}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			original := tc.draft
			err := tc.draft.Validate()
			if (err == nil) != tc.valid || original != tc.draft {
				t.Fatalf("validation changed user data or boundary: %v", err)
			}
			if err != nil {
				var failure *biz.Error
				if !errors.As(err, &failure) || failure.Code != biz.CodeInvalid {
					t.Fatal("validation error not classified", err)
				}
			}
		})
	}
}

type mergeWriterFixture struct {
	terms   []Term
	touches int
	origins []int
	editors []string
}

func (w *mergeWriterFixture) Base() Base { return Base{ID: 1037866200} }
func (w *mergeWriterFixture) Term(context.Context, int64) (Term, error) {
	return Term{}, errors.New("unused")
}
func (w *mergeWriterFixture) All(context.Context) ([]Term, error) { return w.terms, nil }
func (w *mergeWriterFixture) Add(_ context.Context, d Draft, origin int, editor string) (Term, error) {
	value := Term{ID: int64(len(w.terms) + 1), TermBaseID: int64(1037866200), Source: d.Source, Target: d.Target, Tip: d.Tip, Origin: origin, LastEditorName: editor}
	w.terms = append(w.terms, value)
	w.origins = append(w.origins, origin)
	w.editors = append(w.editors, editor)
	return value, nil
}
func (w *mergeWriterFixture) Store(context.Context, Term) (Term, error) {
	return Term{}, errors.New("existing terms must not be replaced by merge")
}
func (w *mergeWriterFixture) Remove(context.Context, Term) error {
	return errors.New("merge must not remove")
}
func (w *mergeWriterFixture) Touch(context.Context) error { w.touches++; return nil }

func TestMergeKeepsSharedTranslationAndDeduplicatesOneBatch(t *testing.T) {
	w := &mergeWriterFixture{terms: []Term{{ID: 4126923484, Source: "東京", Target: "东京", Tip: "human context", Origin: 0}}}
	out, err := Merge(context.Background(), w, []Draft{{Source: "東京", Target: "东京"}, {Source: "東京", Target: "東京都"}, {Source: "大阪", Target: "大阪"}, {Source: "大阪", Target: "大阪"}, {Source: "大阪", Target: "大坂"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Added) != 1 || out.Existed != 2 || len(out.Conflicts) != 2 || w.touches != 1 || len(w.terms) != 2 || w.terms[0].Tip != "human context" || w.origins[0] != 1 || w.editors[0] != "AI" {
		t.Fatalf("merge changed canonical data or revisions: %+v writer=%+v", out, w)
	}
	before := w.touches
	out, err = Merge(context.Background(), w, nil)
	if err != nil || out.Added == nil || out.Conflicts == nil || w.touches != before {
		t.Fatal("empty merge changed revision or returned null arrays", err)
	}
}

func TestMergeStoresSourceOnlyTermAndKeepsItsCanonicalValue(t *testing.T) {
	w := &mergeWriterFixture{}
	out, err := Merge(context.Background(), w, []Draft{{Source: "東京"}})
	if err != nil || len(out.Added) != 1 || out.Added[0].Target != "" || w.touches != 1 {
		t.Fatal("first source-only term did not initialize the glossary", out, err)
	}
	out, err = Merge(context.Background(), w, []Draft{{Source: "東京"}, {Source: "東京", Target: "东京"}})
	if err != nil || out.Existed != 1 || len(out.Conflicts) != 1 || len(w.terms) != 1 || w.terms[0].Target != "" || w.touches != 1 {
		t.Fatal("automatic merge rewrote the canonical source-only term", out, err)
	}
}

func TestTermQueryHasBoundedPageAndExplicitCursor(t *testing.T) {
	for _, limit := range []int{0, -1, 501} {
		if (Query{Limit: limit}).Validate() == nil {
			t.Fatal("unbounded limit accepted", limit)
		}
	}
	for _, limit := range []int{1, 500} {
		if err := (Query{Limit: limit}).Validate(); err != nil {
			t.Fatal(err)
		}
	}
	if (Query{Limit: 20, After: &Cursor{}}).Validate() == nil {
		t.Fatal("zero cursor accepted")
	}
}
