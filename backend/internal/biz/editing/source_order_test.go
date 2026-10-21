package editing

import (
	"context"
	"reflect"
	"sort"
	"testing"

	"poncis/backend/internal/biz"
)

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
func (w *saveOrderWriter) LoadSource(_ context.Context, id int64) (SourcePage, error) {
	return SourcePage{Source: w.sources[id], Kind: "image"}, nil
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
func (w *saveOrderWriter) SetSourceOrder(_ context.Context, _ int64, ids []int64) error {
	for i, id := range ids {
		value := w.sources[id]
		value.Order = int64(i + 1)
		w.sources[id] = value
	}
	return nil
}
func (*saveOrderWriter) Notify(context.Context, int64, int64, string) error { return nil }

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
