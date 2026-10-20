package terminology

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"poncis/backend/internal/biz"
)

func TestDraftValidationCountsUnicodeAndPreservesUserText(t *testing.T) {
	for _, tc := range []struct {
		name  string
		draft Draft
		valid bool
	}{
		{"Japanese boundary", Draft{Source: strings.Repeat("語", 40), Target: "translated", Tip: strings.Repeat("註", 140), Type: 999}, true},
		{"over source boundary", Draft{Source: strings.Repeat("語", 41), Target: "translated", Type: 999}, false},
		{"over target boundary", Draft{Source: "語", Target: strings.Repeat("字", 41), Type: 999}, false},
		{"over tip boundary", Draft{Source: "語", Target: "字", Tip: strings.Repeat("註", 141), Type: 999}, false},
		{"whitespace source", Draft{Source: " \t\n", Target: "字", Type: 999}, false},
		{"source-only term", Draft{Source: "語", Target: "", Type: 999}, true},
		{"whitespace target", Draft{Source: "語", Target: "　", Type: 999}, false},
		{"literal spaces remain", Draft{Source: " 語 ", Target: " 字 ", Type: 999}, true},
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

func TestDraftRequiresAnExplicitSupportedTermType(t *testing.T) {
	for _, kind := range []int{TypePerson, TypePlace, TypeTime, TypeItem, TypeSkill, TypeEvent, TypeOther} {
		if err := (Draft{Source: "term", Type: kind}).Validate(); err != nil {
			t.Fatal("supported terminology type rejected", kind, err)
		}
	}
	for _, kind := range []int{0, -1, 7, 998, 1000} {
		if err := (Draft{Source: "term", Type: kind}).Validate(); err == nil {
			t.Fatal("missing or unsupported terminology type accepted", kind)
		}
	}
}

type mergeWriterFixture struct {
	terms   []Term
	touches int
	editors []string
}

func (w *mergeWriterFixture) Term(context.Context, int64) (Term, error) {
	return Term{}, errors.New("unused")
}
func (w *mergeWriterFixture) All(context.Context) ([]Term, error) { return w.terms, nil }
func (w *mergeWriterFixture) SourceProjectName(context.Context, int64) (string, error) {
	return "chapter one", nil
}
func (w *mergeWriterFixture) Add(_ context.Context, d Draft, editor, sourceProjectName string) (Term, error) {
	value := Term{ID: int64(len(w.terms) + 1), TermBaseID: int64(1037866200), Source: d.Source, Target: d.Target, Tip: d.Tip, CreatorName: editor, SourceProjectName: sourceProjectName, Type: d.Type}
	w.terms = append(w.terms, value)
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
	w := &mergeWriterFixture{terms: []Term{{ID: 4126923484, Source: "東京", Target: "东京", Tip: "human context", Type: TypePlace}}}
	out, err := Merge(context.Background(), w, []Draft{{Source: "東京", Target: "东京", Type: TypePerson}, {Source: "東京", Target: "東京都", Type: TypePerson}, {Source: "大阪", Target: "大阪", Type: TypePlace}, {Source: "大阪", Target: "大阪", Type: TypePlace}, {Source: "大阪", Target: "大坂", Type: TypePlace}}, 7)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Added) != 1 || out.Existed != 2 || len(out.Conflicts) != 2 || w.touches != 1 || len(w.terms) != 2 || w.terms[0].Tip != "human context" || w.editors[0] != "AI" {
		t.Fatalf("merge changed canonical data or revisions: %+v writer=%+v", out, w)
	}
	if out.Added[0].SourceProjectName != "chapter one" || out.Added[0].Type != TypePlace || w.terms[0].SourceProjectName != "" || w.terms[0].Type != TypePlace {
		t.Fatal("merge lost new-term provenance or rewrote an existing source chapter", out, w.terms)
	}
	before := w.touches
	out, err = Merge(context.Background(), w, nil, 7)
	if err != nil || out.Added == nil || out.Conflicts == nil || w.touches != before {
		t.Fatal("empty merge changed revision or returned null arrays", err)
	}
}

func TestMergeStoresSourceOnlyTermAndKeepsItsCanonicalValue(t *testing.T) {
	w := &mergeWriterFixture{}
	out, err := Merge(context.Background(), w, []Draft{{Source: "東京", Type: 999}}, 7)
	if err != nil || len(out.Added) != 1 || out.Added[0].Target != "" || w.touches != 1 {
		t.Fatal("first source-only term did not initialize the glossary", out, err)
	}
	out, err = Merge(context.Background(), w, []Draft{{Source: "東京", Type: 999}, {Source: "東京", Target: "东京", Type: 999}}, 7)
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

// serviceRepository is an in-memory natural-key store. It serializes every command like the real
// bank lock and rolls the whole command back on error.
type serviceRepository struct {
	baseID           int64
	rows             []Term
	nextID           int64
	touches          int
	contextProjectID int64
}

func newServiceRepository() *serviceRepository {
	return &serviceRepository{baseID: 5, nextID: 100}
}

func (r *serviceRepository) Bases(context.Context, BaseQuery) ([]Base, error) {
	return []Base{{ID: r.baseID}}, nil
}
func (r *serviceRepository) BaseForSet(context.Context, int64) (Base, error) {
	return Base{ID: r.baseID}, nil
}
func (r *serviceRepository) Base(context.Context, int64) (Base, error) {
	return Base{ID: r.baseID}, nil
}
func (r *serviceRepository) Term(_ context.Context, id int64) (Term, error) {
	for _, row := range r.current() {
		if row.ID == id {
			return row, nil
		}
	}
	return Term{}, &biz.Error{Code: biz.CodeNotFound, Message: "Term not found"}
}
func (r *serviceRepository) History(_ context.Context, id int64) ([]Revision, error) {
	var located Term
	found := false
	for _, row := range r.rows {
		if row.ID == id {
			located, found = row, true
			break
		}
	}
	if !found {
		return nil, &biz.Error{Code: biz.CodeNotFound, Message: "Term not found"}
	}
	values := []Revision{}
	for _, row := range r.rows {
		if row.TermBaseID == located.TermBaseID && row.Source == located.Source {
			values = append(values, row)
		}
	}
	return values, nil
}
func (r *serviceRepository) Terms(context.Context, int64, Query) ([]Term, error) {
	return r.current(), nil
}
func (r *serviceRepository) Context(_ context.Context, projectID int64) (TermContext, error) {
	r.contextProjectID = projectID
	return TermContext{Base: Base{ID: r.baseID}, Terms: r.current()}, nil
}
func (r *serviceRepository) Within(_ context.Context, _ int64, actorID int64, run func(Writer) error) error {
	before, beforeTouches := append([]Term(nil), r.rows...), r.touches
	err := run(&serviceWriter{repository: r, actorID: actorID})
	if err != nil {
		r.rows, r.touches = before, beforeTouches
	}
	return err
}
func (r *serviceRepository) current() []Term {
	latest := map[string]Term{}
	for _, row := range r.rows {
		if existing, found := latest[row.Source]; !found || row.ID > existing.ID {
			latest[row.Source] = row
		}
	}
	values := make([]Term, 0, len(latest))
	for _, row := range latest {
		values = append(values, row)
	}
	return values
}
func (r *serviceRepository) next() int64 {
	r.nextID++
	return r.nextID
}

type serviceWriter struct {
	repository *serviceRepository
	actorID    int64
}

func (w *serviceWriter) Term(_ context.Context, id int64) (Term, error) {
	for _, row := range w.repository.current() {
		if row.ID == id {
			return row, nil
		}
	}
	return Term{}, &biz.Error{Code: biz.CodeNotFound, Message: "Term not found"}
}
func (w *serviceWriter) All(context.Context) ([]Term, error) { return w.repository.current(), nil }
func (w *serviceWriter) SourceProjectName(context.Context, int64) (string, error) {
	return "chapter", nil
}
func (w *serviceWriter) Add(_ context.Context, draft Draft, creatorName, sourceProjectName string) (Term, error) {
	value := Term{ID: w.repository.next(), TermBaseID: w.repository.baseID, Source: draft.Source, Target: draft.Target, Tip: draft.Tip, Type: draft.Type,
		SourceProjectName: sourceProjectName, CreatorName: creatorName}
	return w.store(value), nil
}
func (w *serviceWriter) Store(_ context.Context, value Term) (Term, error) {
	value.ID = w.repository.next()
	return w.store(value), nil
}
func (w *serviceWriter) store(value Term) Term {
	if w.actorID > 0 {
		actor := w.actorID
		value.CreatedBy = &actor
	} else {
		value.CreatedBy = nil
	}
	value.CreatedAt = time.UnixMilli(w.repository.next())
	w.repository.rows = append(w.repository.rows, value)
	// The shared save contract retains the five newest records of one natural key.
	kept := make([]Term, 0, len(w.repository.rows))
	seen := 0
	for index := len(w.repository.rows) - 1; index >= 0; index-- {
		row := w.repository.rows[index]
		if row.TermBaseID == value.TermBaseID && row.Source == value.Source {
			seen++
			if seen > 5 {
				continue
			}
		}
		kept = append(kept, row)
	}
	for left, right := 0, len(kept)-1; left < right; left, right = left+1, right-1 {
		kept[left], kept[right] = kept[right], kept[left]
	}
	w.repository.rows = kept
	return value
}
func (w *serviceWriter) Remove(_ context.Context, term Term) error {
	kept := make([]Term, 0, len(w.repository.rows))
	for _, row := range w.repository.rows {
		if row.TermBaseID == term.TermBaseID && row.Source == term.Source {
			continue
		}
		kept = append(kept, row)
	}
	w.repository.rows = kept
	return nil
}
func (w *serviceWriter) Touch(context.Context) error {
	w.repository.touches++
	return nil
}

func TestAddEditAndRemoveFollowTheNaturalKey(t *testing.T) {
	ctx := context.Background()
	repository := newServiceRepository()
	service, err := NewService(repository)
	if err != nil {
		t.Fatal(err)
	}
	actor := biz.Actor{ID: 7, Name: "human author"}
	if _, err := service.Add(ctx, biz.Actor{Name: "missing"}, AddCommand{BaseID: 5, Draft: Draft{Source: "原", Type: 999}}); err == nil {
		t.Fatal("save without a real actor accepted")
	}
	first, err := service.Add(ctx, actor, AddCommand{BaseID: 5, Draft: Draft{Source: "東京", Target: "东京", Type: 999}})
	if err != nil || first.CreatedBy == nil || *first.CreatedBy != actor.ID || first.CreatorName != actor.Name {
		t.Fatal("creation lost its real actor", first, err)
	}
	if _, err = service.Add(ctx, actor, AddCommand{BaseID: 5, Draft: Draft{Source: "東京", Target: "東京都", Type: 999}}); err == nil {
		t.Fatal("duplicate current source accepted")
	}
	appended, err := service.Edit(ctx, biz.Actor{ID: 9, Name: "human editor"}, EditCommand{ID: first.ID, Draft: Draft{Source: "東京", Target: "東京", Tip: "今", Type: TypePlace}})
	if err != nil || appended.ID == first.ID || appended.CreatedBy == nil || *appended.CreatedBy != 9 || appended.CreatorName != "human editor" {
		t.Fatal("append did not record the saving actor", appended, err)
	}
	if _, err = service.Edit(ctx, actor, EditCommand{ID: first.ID, Draft: Draft{Source: "東京", Target: "stale", Type: 999}}); err == nil {
		t.Fatal("a record identifier that is no longer current was accepted")
	}
	history, err := service.History(ctx, appended.ID)
	if err != nil || len(history) != 2 || history[0].ID != first.ID || history[1].ID != appended.ID {
		t.Fatal("history did not return the natural group oldest first", history, err)
	}
	renamed, err := service.Edit(ctx, actor, EditCommand{ID: appended.ID, Draft: Draft{Source: "大阪", Target: "大阪", Type: TypePlace}})
	if err != nil || renamed.Source != "大阪" {
		t.Fatal("changed source did not create the new natural group", renamed, err)
	}
	for _, row := range repository.rows {
		if row.Source == "東京" {
			t.Fatal("changed source left the old natural group behind")
		}
	}
	if history, err = service.History(ctx, renamed.ID); err != nil || len(history) != 1 || history[0].Source != "大阪" {
		t.Fatal("new natural group kept the old text's history", history, err)
	}
	if _, err = service.Add(ctx, actor, AddCommand{BaseID: 5, Draft: Draft{Source: "京都", Type: 999}}); err != nil {
		t.Fatal(err)
	}
	if _, err = service.Edit(ctx, actor, EditCommand{ID: renamed.ID, Draft: Draft{Source: "京都", Target: "占位", Type: 999}}); err == nil {
		t.Fatal("changed source overwrote another current term")
	}
	if retained, err := repository.Term(ctx, renamed.ID); err != nil || retained.Source != "大阪" {
		t.Fatal("conflicting rename mutated the current term", retained, err)
	}
}

func TestRemoveDeletesEveryRecordAndRetentionKeepsFive(t *testing.T) {
	ctx := context.Background()
	repository := newServiceRepository()
	service, _ := NewService(repository)
	actor := biz.Actor{ID: 11, Name: "editor"}
	current, err := service.Add(ctx, actor, AddCommand{BaseID: 5, Draft: Draft{Source: "履歴", Target: "历史", Type: 999}})
	if err != nil {
		t.Fatal(err)
	}
	for edit := 1; edit <= 6; edit++ {
		current, err = service.Edit(ctx, actor, EditCommand{ID: current.ID, Draft: Draft{Source: "履歴", Target: "历史" + string(rune('0'+edit)), Type: 999}})
		if err != nil {
			t.Fatal(err)
		}
	}
	history, err := service.History(ctx, current.ID)
	if err != nil || len(history) != 5 {
		t.Fatal("retention did not keep the five newest records", len(history), err)
	}
	for index := 1; index < len(history); index++ {
		if history[index].ID <= history[index-1].ID {
			t.Fatal("retained records are not ordered by identity", history)
		}
	}
	if _, err = service.Edit(ctx, actor, EditCommand{ID: current.ID, Remove: true}); err != nil {
		t.Fatal("remove failed", err)
	}
	if len(repository.rows) != 0 {
		t.Fatal("remove left records of the natural group behind", repository.rows)
	}
	if _, err = service.History(ctx, current.ID); err == nil {
		t.Fatal("removed natural group still answered with history")
	}
}

func TestContextReturnsTheRepositoryTermContextWithoutCopying(t *testing.T) {
	ctx := context.Background()
	repository := newServiceRepository()
	service, err := NewService(repository)
	if err != nil {
		t.Fatal(err)
	}
	created, err := service.Add(ctx, biz.Actor{ID: 7, Name: "reader"}, AddCommand{BaseID: 5, Draft: Draft{Source: "東京", Target: "东京", Type: TypePlace}})
	if err != nil {
		t.Fatal(err)
	}
	value, err := service.Context(ctx, 42)
	if err != nil || repository.contextProjectID != 42 || value.Base.ID != repository.baseID || len(value.Terms) != 1 || value.Terms[0].ID != created.ID || value.Terms[0].Source != "東京" {
		t.Fatalf("context did not return the repository result unchanged: %+v, %v", value, err)
	}
}
