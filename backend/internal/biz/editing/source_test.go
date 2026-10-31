package editing

import (
	"context"
	"errors"
	"math"
	"poncis/backend/internal/biz"
	"reflect"
	"sort"
	"strings"
	"testing"
)

func pointer[T any](v T) *T { return &v }
func originalPage() SourcePage {
	return SourcePage{Source: Source{ID: 466561496, ProjectID: 703916114, PageID: 812119224, Order: 2, Raw: "原文", X: pointer(0.2), Y: pointer(0.3), Requirement: "required"}, Kind: "image"}
}
func TestOriginalEditsDistinguishTextMarkersAndStructure(t *testing.T) {
	p := originalPage()
	if _, err := p.Apply(SourcePatch{X: pointer(0.6), Y: pointer(0.7)}); err != nil {
		t.Fatalf("marker edit failed: %v", err)
	}
	if *p.Source.X != 0.2 || *p.Source.Y != 0.3 {
		t.Fatal("patch mutated input marker")
	}
	if _, err := p.Apply(SourcePatch{Raw: pointer("新原文")}); err != nil {
		t.Fatalf("text edit failed: %v", err)
	}
	if _, err := p.Apply(SourcePatch{Raw: pointer("原文")}); err != nil {
		t.Fatalf("identical text was rejected: %v", err)
	}
	clear, err := p.Apply(SourcePatch{ClearPosition: true, X: pointer(0.6), Y: pointer(0.7)})
	if err != nil || clear.X != nil || clear.Y != nil || p.Source.X == nil {
		t.Fatal("explicit clear was not authoritative or mutated input")
	}
	position := int64(5)
	moved, err := p.Apply(SourcePatch{Order: &position})
	if err != nil || moved.Order != 5 {
		t.Fatalf("explicit order intent lost: %+v %v", moved, err)
	}
	position = 9
	if moved.Order != 5 {
		t.Fatal("accepted order position aliases caller input")
	}
}

// A text page has exactly one derived classification; blank raw values are valid separators and
// stay stored as written. No client input and no ignored state exists.
func TestTextPageRequirementIsDerived(t *testing.T) {
	for _, raw := range []string{"", " ", "\t\n", "\u00a0", "\u3000", "\u2003\r\n"} {
		p := originalPage()
		p.Kind = "text"
		gap, err := p.Apply(SourcePatch{Raw: pointer(raw)})
		if err != nil || gap.Requirement != "separator" || gap.Raw != raw {
			t.Fatalf("blank text line %q was not kept as a separator: %+v %v", raw, gap, err)
		}
		p.Source = gap
		filled, err := p.Apply(SourcePatch{Raw: pointer("text")})
		if err != nil || filled.Requirement != "required" {
			t.Fatalf("filled separator did not become required: %+v %v", filled, err)
		}
	}
	image := originalPage()
	image.Source.Raw = ""
	blank, err := image.Apply(SourcePatch{Raw: pointer("  ")})
	if err != nil || blank.Requirement != "required" {
		t.Fatalf("image line requirement is not always required: %+v %v", blank, err)
	}
}

func TestOriginalPatchRejectsUnavailableAndInvalidValues(t *testing.T) {
	cases := []struct {
		name    string
		prepare func(*SourcePage)
		patch   SourcePatch
		code    biz.Code
	}{
		{"archived page", func(p *SourcePage) { p.ProjectArchived = true }, SourcePatch{}, biz.CodeConflict},
		{"nan", nil, SourcePatch{X: pointer(math.NaN())}, biz.CodeInvalid},
		{"infinity", nil, SourcePatch{Y: pointer(math.Inf(1))}, biz.CodeInvalid},
		{"range", nil, SourcePatch{X: pointer(-0.1)}, biz.CodeInvalid},
		{"near lower edge", nil, SourcePatch{X: pointer(-0.00001)}, biz.CodeInvalid},
		{"near upper edge", nil, SourcePatch{Y: pointer(1.00001)}, biz.CodeInvalid},
		{"half marker", func(p *SourcePage) { p.Source.X = nil; p.Source.Y = nil }, SourcePatch{X: pointer(0.5)}, biz.CodeInvalid},
		{"position", nil, SourcePatch{PositionType: pointer("other")}, biz.CodeInvalid},
		{"zero order", nil, SourcePatch{Order: pointer(int64(0))}, biz.CodeInvalid},
		{"negative order", nil, SourcePatch{Order: pointer(int64(-2))}, biz.CodeInvalid},
		{"character limit", nil, SourcePatch{Raw: pointer(strings.Repeat("あ", MaxBodyCharacters+1))}, biz.CodeInvalid},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := originalPage()
			if tc.prepare != nil {
				tc.prepare(&p)
			}
			_, err := p.Apply(tc.patch)
			var failure *biz.Error
			if !errors.As(err, &failure) || failure.Code != tc.code {
				t.Fatalf("want %s, got %v", tc.code, err)
			}
		})
	}
}

func TestSourceMarkerPrecisionIsSharedByEditAndBothCreationCommands(t *testing.T) {
	x, y := 0.123456789, 0.987654321
	if RoundSourceCoordinatePointer(nil) != nil {
		t.Fatal("absent coordinate gained a value")
	}
	if got := RoundSourceCoordinatePointer(&x); got == nil || *got != 0.1235 || x != 0.123456789 {
		t.Fatal("pointer rounding changed caller input or precision", got, x)
	}
	page := originalPage()
	updated, err := page.Apply(SourcePatch{X: &x, Y: &y})
	if err != nil || *updated.X != 0.1235 || *updated.Y != 0.9877 {
		t.Fatal("edit did not use four decimal places", updated, err)
	}
	if x != 0.123456789 || y != 0.987654321 || *page.Source.X != 0.2 {
		t.Fatal("rounding modified caller input")
	}
	for _, edge := range []float64{0, 1} {
		got, err := page.Apply(SourcePatch{X: &edge, Y: &edge})
		if err != nil || *got.X != edge || *got.Y != edge {
			t.Fatal("valid page edge changed", got, err)
		}
	}
	w := &saveOrderWriter{sources: map[int64]Source{}, next: 900}
	created, err := AddSource(context.Background(), w, SourceDraft{PageID: 11, Source: Source{X: &x, Y: &y}})
	if err != nil || *created.X != 0.1235 || *created.Y != 0.9877 {
		t.Fatal("single add did not use four decimal places", created, err)
	}
	r := &saveOrderRepository{sources: map[int64]Source{}}
	service, _ := NewService(r)
	result, err := service.Save(context.Background(), biz.Actor{ID: 9}, SaveCommand{ProjectID: 2, Pages: []PageEdits{{PageID: 11,
		Entries: []EntryEdits{{ClientKey: "new", Source: &SourcePatch{X: &x, Y: &y}}},
	}}})
	if err != nil || len(result.Pages) != 1 || len(result.Pages[0].Sources) != 1 {
		t.Fatal("page creation failed", result, err)
	}
	got := result.Pages[0].Sources[0]
	if *got.X != 0.1235 || *got.Y != 0.9877 || x != 0.123456789 || y != 0.987654321 {
		t.Fatal("page creation changed input or did not round", got)
	}
}

func TestSourceOrderUsesOneFinalLayoutWithStableUnspecifiedEntries(t *testing.T) {
	current := []Source{{ID: 10, Order: 1, Raw: "A"}, {ID: 20, Order: 2, Raw: "B"}, {ID: 30, Order: 3, Raw: "C"}, {ID: 40, Order: 4, Raw: "new"}}
	for _, tc := range []struct {
		name   string
		orders map[int64]int64
		want   []int64
	}{
		{"swap", map[int64]int64{10: 2, 20: 1}, []int64{20, 10, 30, 40}},
		{"insert and move", map[int64]int64{40: 2, 20: 4, 30: 3}, []int64{10, 40, 30, 20}},
		{"single move", map[int64]int64{30: 1}, []int64{30, 10, 20, 40}},
		{"append default", nil, []int64{10, 20, 30, 40}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			layout, err := ArrangeSources(current, tc.orders)
			if err != nil || !reflect.DeepEqual(sourceIDs(layout), tc.want) {
				t.Fatal(layout, err)
			}
			for i, value := range layout {
				if value.Order != int64(i+1) {
					t.Fatal("non-contiguous result", layout)
				}
			}
			if current[0].Order != 1 || current[0].ID != 10 || current[0].Raw != "A" {
				t.Fatal("mutated input", current)
			}
		})
	}
	for _, orders := range []map[int64]int64{{10: 1, 20: 1}, {10: 0}, {10: -1}, {10: 5}, {99: 1}} {
		if _, err := ArrangeSources(current, orders); err == nil {
			t.Fatal("invalid explicit order accepted", orders)
		}
	}
}

type saveOrderRepository struct {
	Repository
	sources map[int64]Source
}
type saveOrderWriter struct {
	SaveWriter
	sources map[int64]Source
	next    int64
}

func (r *saveOrderRepository) WithinSave(ctx context.Context, _ int64, _ SaveCommand, run func(SaveWriter) (SaveResult, error)) (SaveResult, error) {
	w := &saveOrderWriter{sources: map[int64]Source{}, next: 900}
	for id, value := range r.sources {
		w.sources[id] = value
	}
	result, err := run(w)
	if err == nil {
		r.sources = w.sources
	}
	return result, err
}
func (*saveOrderWriter) LockPage(context.Context, int64) (PageState, error) {
	return PageState{Page: Page{ID: 11, ProjectID: 2, Kind: "image"}}, nil
}
func (w *saveOrderWriter) PageSources(context.Context, int64) ([]Source, error) {
	values := []Source{}
	for _, value := range w.sources {
		values = append(values, value)
	}
	sort.Slice(values, func(i, j int) bool { return values[i].Order < values[j].Order })
	return values, nil
}
func (w *saveOrderWriter) StoreSource(_ context.Context, value Source) (Source, error) {
	w.sources[value.ID] = value
	return value, nil
}
func (w *saveOrderWriter) CreateSource(_ context.Context, _ PageState, value Source) (Source, error) {
	value.ID = w.next
	w.next++
	w.sources[value.ID] = value
	return value, nil
}
func (w *saveOrderWriter) DeleteSource(_ context.Context, value Source) error {
	delete(w.sources, value.ID)
	return nil
}
func (w *saveOrderWriter) SetSourceOrder(_ context.Context, _ int64, ids []int64) error {
	for i, id := range ids {
		value := w.sources[id]
		value.Order = int64(i + 1)
		w.sources[id] = value
	}
	return nil
}
func (*saveOrderWriter) Notify(_ context.Context, _, objectID int64, kind string) error {
	if kind != "page" || objectID != 11 {
		return errors.New("document command must emit a page invalidation")
	}
	return nil
}

func TestPageSaveSettlesSourceOrdersTogetherAndRejectsUnavailablePositions(t *testing.T) {
	base := func() *saveOrderRepository {
		return &saveOrderRepository{sources: map[int64]Source{
			10: {ID: 10, ProjectID: 2, PageID: 11, Order: 1, Raw: "A"}, 20: {ID: 20, ProjectID: 2, PageID: 11, Order: 2, Raw: "B"}, 30: {ID: 30, ProjectID: 2, PageID: 11, Order: 3, Raw: "C"},
		}}
	}
	for _, reverse := range []bool{false, true} {
		r := base()
		s, _ := NewService(r)
		entries := []EntryEdits{{SourceID: 10, Source: &SourcePatch{Raw: new("edited"), X: new(0.123456), Y: new(0.876543), Order: new(int64(2))}}, {SourceID: 20, Source: &SourcePatch{Order: new(int64(1))}}}
		if reverse {
			entries[0], entries[1] = entries[1], entries[0]
		}
		result, err := s.Save(context.Background(), biz.Actor{ID: 9}, SaveCommand{ProjectID: 2, Pages: []PageEdits{{PageID: 11, Entries: entries}}})
		if err != nil || !reflect.DeepEqual(sourceIDs(result.Pages[0].Sources), []int64{20, 10, 30}) {
			t.Fatal("request array order changed final layout", result, err)
		}
		changed := r.sources[10]
		if changed.Raw != "edited" || changed.X == nil || *changed.X != 0.1235 || changed.Y == nil || *changed.Y != 0.8765 || r.sources[20].Raw != "B" {
			t.Fatal("reordering lost original edits or changed untouched content", r.sources)
		}
	}
	r := base()
	s, _ := NewService(r)
	result, err := s.Save(context.Background(), biz.Actor{ID: 9}, SaveCommand{ProjectID: 2, Pages: []PageEdits{{PageID: 11, Entries: []EntryEdits{
		{SourceID: 20, Source: &SourcePatch{Order: new(int64(4))}},
		{ClientKey: "new", Source: &SourcePatch{Raw: new("new"), Order: new(int64(2))}},
		{SourceID: 30, Source: &SourcePatch{Order: new(int64(3))}},
	}}}})
	if err != nil || !reflect.DeepEqual(sourceIDs(result.Pages[0].Sources), []int64{10, 900, 30, 20}) || result.Pages[0].SourceIDs["new"] != 900 {
		t.Fatal("new and saved positions were not settled together", result, err)
	}
	for _, entries := range [][]EntryEdits{
		{{SourceID: 10, Source: &SourcePatch{Order: new(int64(1))}}, {SourceID: 20, Source: &SourcePatch{Order: new(int64(1))}}},
		{{ClientKey: "unavailable", Source: &SourcePatch{Raw: new("not saved elsewhere"), Order: new(int64(5))}}},
	} {
		r := base()
		s, _ := NewService(r)
		_, err := s.Save(context.Background(), biz.Actor{ID: 9}, SaveCommand{ProjectID: 2, Pages: []PageEdits{{PageID: 11, Entries: entries}}})
		if err == nil || len(r.sources) != 3 || r.sources[10].Order != 1 || r.sources[20].Order != 2 {
			t.Fatal("invalid positions committed a partial page", r.sources, err)
		}
	}
}

func TestPageSaveDeletesEntriesAlongsideAdditionsAndEdits(t *testing.T) {
	for _, deleteFirst := range []bool{false, true} {
		r := &saveOrderRepository{sources: map[int64]Source{
			10: {ID: 10, ProjectID: 2, PageID: 11, Order: 1, Raw: "A"},
			20: {ID: 20, ProjectID: 2, PageID: 11, Order: 2, Raw: "B"},
			30: {ID: 30, ProjectID: 2, PageID: 11, Order: 3, Raw: "C"},
			40: {ID: 40, ProjectID: 2, PageID: 11, Order: 4, Raw: "D"},
		}}
		entries := []EntryEdits{
			{ClientKey: "new", Source: &SourcePatch{Raw: new("new")}},
			{SourceID: 30, Source: &SourcePatch{Raw: new("edited"), Order: new(int64(2))}},
			{SourceID: 10, Delete: true},
			{SourceID: 20, Delete: true},
		}
		if deleteFirst {
			entries = append(entries[2:4:4], entries[:2]...)
		}
		s, _ := NewService(r)
		result, err := s.Save(context.Background(), biz.Actor{ID: 9}, SaveCommand{ProjectID: 2, Pages: []PageEdits{{PageID: 11, Entries: entries}}})
		if err != nil || len(result.Pages) != 1 || !reflect.DeepEqual(sourceIDs(result.Pages[0].Sources), []int64{40, 30, 900}) {
			t.Fatal("deletion/addition order changed the saved layout", result, err)
		}
		if len(r.sources) != 3 || r.sources[30].Raw != "edited" || result.Pages[0].SourceIDs["new"] != 900 {
			t.Fatal("save lost its surviving edits or retained deleted entries", r.sources, result)
		}
		for i, source := range result.Pages[0].Sources {
			if source.Order != int64(i+1) {
				t.Fatal("survivors were not numbered continuously", result)
			}
		}
	}
}

func TestPageSaveCanDeleteEveryEntry(t *testing.T) {
	r := &saveOrderRepository{sources: map[int64]Source{
		10: {ID: 10, ProjectID: 2, PageID: 11, Order: 1, Raw: "A"},
		20: {ID: 20, ProjectID: 2, PageID: 11, Order: 2, Raw: "B"},
	}}
	s, _ := NewService(r)
	result, err := s.Save(context.Background(), biz.Actor{ID: 9}, SaveCommand{ProjectID: 2, Pages: []PageEdits{{PageID: 11, Entries: []EntryEdits{
		{SourceID: 10, Delete: true}, {SourceID: 20, Delete: true},
	}}}})
	if err != nil || len(result.Pages) != 1 || len(result.Pages[0].Sources) != 0 || len(r.sources) != 0 {
		t.Fatal("whole-page deletion did not return the empty saved layout", result, r.sources, err)
	}
}

func TestPageSaveRejectsInvalidDeletionWithoutPartialWrites(t *testing.T) {
	for _, entries := range [][]EntryEdits{
		{{SourceID: 10, Delete: true, Source: &SourcePatch{Raw: new("edited")}}},
		{{SourceID: 10, Delete: true, Translation: &TranslationEdit{Content: "译文"}}},
		{{SourceID: 10, Delete: true, Proof: &ProofEdit{Content: "校对"}}},
		{{SourceID: 10, Delete: true, ClientKey: "new"}},
		{{ClientKey: "new", Delete: true, Source: &SourcePatch{Raw: new("new")}}},
		{{SourceID: 99, Delete: true}},
		{{SourceID: 10, Delete: true}, {SourceID: 10, Delete: true}},
		{{SourceID: 10, Delete: true}, {SourceID: 20, Source: &SourcePatch{Order: new(int64(2))}}},
		{{SourceID: 10, Delete: true}, {SourceID: 20, Source: &SourcePatch{Raw: new(strings.Repeat("字", MaxBodyCharacters+1))}}},
	} {
		r := &saveOrderRepository{sources: map[int64]Source{
			10: {ID: 10, ProjectID: 2, PageID: 11, Order: 1, Raw: "A"},
			20: {ID: 20, ProjectID: 2, PageID: 11, Order: 2, Raw: "B"},
		}}
		s, _ := NewService(r)
		_, err := s.Save(context.Background(), biz.Actor{ID: 9}, SaveCommand{ProjectID: 2, Pages: []PageEdits{{PageID: 11, Entries: entries}}})
		if err == nil || len(r.sources) != 2 || r.sources[10].Raw != "A" || r.sources[20].Raw != "B" || r.sources[20].Order != 2 {
			t.Fatal("invalid save committed a partial deletion", entries, r.sources, err)
		}
	}
}
