package editing

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"poncis/backend/internal/biz"
)

type pageCommandRepository struct {
	DocumentRepository
	page         PageState
	asset        AssetReference
	sources      map[int64]Source
	notifyErr    error
	failSourceID int64
	commits      int
	assetWrites  int
	sourceWrites int
	actorID      int64
	events       []biz.Event
}

type pageCommandWriter struct {
	DocumentWriter
	repository *pageCommandRepository
	page       PageState
	sources    map[int64]Source
	events     []biz.Event
}

func (r *pageCommandRepository) WithinDocument(ctx context.Context, actorID int64, run func(DocumentWriter) error) error {
	r.actorID = actorID
	w := &pageCommandWriter{repository: r, page: r.page, sources: map[int64]Source{}}
	for id, source := range r.sources {
		w.sources[id] = source
	}
	if err := run(w); err != nil {
		return err
	}
	r.page, r.sources = w.page, w.sources
	r.events = w.events
	r.commits++
	return nil
}

func (w *pageCommandWriter) LockPage(context.Context, int64) (PageState, error) {
	return w.page, nil
}
func (w *pageCommandWriter) Asset(_ context.Context, projectID, assetID int64) (AssetReference, error) {
	asset := w.repository.asset
	if asset.ProjectID != projectID || asset.ID != assetID {
		return AssetReference{}, &biz.Error{Code: biz.CodeNotFound, Message: "Asset not found"}
	}
	return asset, nil
}
func (w *pageCommandWriter) ReplacePageAsset(_ context.Context, state PageState, asset AssetReference) (Page, error) {
	w.repository.assetWrites++
	next := state.Page
	next.AssetID = new(asset.ID)
	next.Name = asset.Name
	w.page.Page = next
	return next, nil
}
func (w *pageCommandWriter) PageSources(context.Context, int64) ([]Source, error) {
	values := []Source{}
	for _, source := range w.sources {
		values = append(values, source)
	}
	return values, nil
}
func (w *pageCommandWriter) LoadSource(_ context.Context, id int64) (SourcePage, error) {
	return SourcePage{Source: w.sources[id], Kind: w.page.Page.Kind, ProjectArchived: w.page.ProjectArchived}, nil
}
func (w *pageCommandWriter) StoreSource(_ context.Context, change Source) (Source, error) {
	w.repository.sourceWrites++
	if change.ID == w.repository.failSourceID {
		return Source{}, errors.New("source history write failed")
	}
	stored := change
	w.sources[stored.ID] = stored
	return stored, nil
}
func (w *pageCommandWriter) DeleteSource(_ context.Context, value Source) error {
	w.repository.sourceWrites++
	if value.ID == w.repository.failSourceID {
		return errors.New("source history write failed")
	}
	delete(w.sources, value.ID)

	return nil
}
func (w *pageCommandWriter) SetSourceOrder(_ context.Context, _ int64, ids []int64) error {
	for i, id := range ids {
		value := w.sources[id]
		value.Order = int64(i + 1)
		w.sources[id] = value
	}
	return nil
}
func (w *pageCommandWriter) Notify(_ context.Context, projectID, objectID int64, kind string) error {
	w.events = append(w.events, biz.Event{ProjectID: projectID, ObjectID: objectID, Kind: kind})
	return w.repository.notifyErr
}

func newPageCommandRepository() *pageCommandRepository {
	return &pageCommandRepository{
		page:  PageState{Page: Page{ID: 11, ProjectID: 2, Name: "old.jpg", DisplayName: "我的页面", Kind: "image", OrderKey: 1, AssetID: new(int64(9))}},
		asset: AssetReference{ID: 7, ProjectID: 2, Name: "replacement.png", Status: "ready", AccessState: "open", Purpose: "source_image"},
		sources: map[int64]Source{
			31: {ID: 31, ProjectID: 2, PageID: 11, Order: 1, Raw: "原文一", Requirement: "required"},
			32: {ID: 32, ProjectID: 2, PageID: 11, Order: 2, Raw: "原文二", Requirement: "required"},
		},
	}
}

func TestReplaceAssetKeepsPageAndEntriesOrRollsBack(t *testing.T) {
	for _, row := range []struct {
		name   string
		change func(*pageCommandRepository, *PageAssetReplacement)
		code   biz.Code
	}{
		{"replace image", func(*pageCommandRepository, *PageAssetReplacement) {}, ""},
		{"replace text", func(r *pageCommandRepository, _ *PageAssetReplacement) {
			r.page.Page.Kind = "text"
			r.asset.Name, r.asset.Purpose = "original.txt", "source_text"
		}, ""},
		{"missing page", func(_ *pageCommandRepository, in *PageAssetReplacement) { in.PageID = 0 }, biz.CodeInvalid},
		{"missing asset", func(_ *pageCommandRepository, in *PageAssetReplacement) { in.AssetID = 0 }, biz.CodeInvalid},
		{"folder page", func(r *pageCommandRepository, _ *PageAssetReplacement) { r.page.Page.Kind = "folder" }, biz.CodeInvalid},
		{"archived project", func(r *pageCommandRepository, _ *PageAssetReplacement) { r.page.ProjectArchived = true }, biz.CodeConflict},
		{"foreign asset", func(r *pageCommandRepository, _ *PageAssetReplacement) { r.asset.ProjectID = 4 }, biz.CodeNotFound},
		{"asset not ready", func(r *pageCommandRepository, _ *PageAssetReplacement) { r.asset.Status = "pending" }, biz.CodeInvalid},
		{"asset inaccessible", func(r *pageCommandRepository, _ *PageAssetReplacement) { r.asset.AccessState = "blocked" }, biz.CodeInvalid},
		{"wrong purpose", func(r *pageCommandRepository, _ *PageAssetReplacement) { r.asset.Purpose = "export" }, biz.CodeInvalid},
		{"notification rollback", func(r *pageCommandRepository, _ *PageAssetReplacement) {
			r.notifyErr = errors.New("notification failed")
		}, ""},
	} {
		t.Run(row.name, func(t *testing.T) {
			r := newPageCommandRepository()
			in := PageAssetReplacement{PageID: 11, AssetID: 7}
			row.change(r, &in)
			original, sources := r.page, r.sources
			s, _ := NewDocumentService(r)
			value, err := s.ReplaceAsset(context.Background(), biz.Actor{ID: 88}, in)
			if row.code != "" {
				var failure *biz.Error
				if !errors.As(err, &failure) || failure.Code != row.code || r.assetWrites != 0 {
					t.Fatal("invalid asset replacement was written", err, r.assetWrites)
				}
			} else if !errors.Is(err, r.notifyErr) {
				t.Fatal(err)
			}
			if err != nil {
				if r.commits != 0 || !reflect.DeepEqual(r.page, original) || !reflect.DeepEqual(r.sources, sources) {
					t.Fatal("failed asset replacement partly committed")
				}
				return
			}
			if r.commits != 1 || r.actorID != 88 || value.ID != original.Page.ID || value.ProjectID != original.Page.ProjectID || value.Name != r.asset.Name || value.DisplayName != original.Page.DisplayName || value.Kind != original.Page.Kind || value.AssetID == nil || *value.AssetID != 7 || !reflect.DeepEqual(r.sources, sources) {
				t.Fatal("asset replacement altered page identity or entries", value, r.page, r.sources)
			}
		})
	}
}

func TestClearSourcesValidatesEveryCapturedRowBeforeDeleting(t *testing.T) {
	for _, row := range []struct {
		name   string
		change func(*pageCommandRepository, *ClearSourcesCommand)
		code   biz.Code
	}{
		{"missing row", func(_ *pageCommandRepository, in *ClearSourcesCommand) { in.Sources = in.Sources[:1] }, biz.CodeConflict},
		{"foreign row", func(_ *pageCommandRepository, in *ClearSourcesCommand) { in.Sources[1].ID = 99 }, biz.CodeConflict},
		{"duplicate row", func(_ *pageCommandRepository, in *ClearSourcesCommand) { in.Sources[1] = in.Sources[0] }, biz.CodeInvalid},
		{"missing page", func(_ *pageCommandRepository, in *ClearSourcesCommand) { in.PageID = 0 }, biz.CodeInvalid},
		{"archived project", func(r *pageCommandRepository, _ *ClearSourcesCommand) { r.page.ProjectArchived = true }, biz.CodeConflict},
		{"folder page", func(r *pageCommandRepository, _ *ClearSourcesCommand) { r.page.Page.Kind = "folder" }, biz.CodeInvalid},
	} {
		t.Run(row.name, func(t *testing.T) {
			r := newPageCommandRepository()
			in := ClearSourcesCommand{PageID: 11, Sources: []SourceExpectation{{ID: 31}, {ID: 32}}}
			row.change(r, &in)
			s, _ := NewDocumentService(r)
			_, err := s.ClearSources(context.Background(), biz.Actor{ID: 88}, in)
			var failure *biz.Error
			if !errors.As(err, &failure) || failure.Code != row.code || r.commits != 0 || r.sourceWrites != 0 {
				t.Fatal("invalid clear deleted before validating the entire snapshot", err, r.commits, r.sourceWrites)
			}
		})
	}
}

func TestClearSourcesDeletesAtomically(t *testing.T) {
	for _, failure := range []string{"success", "delete", "notification"} {
		t.Run(failure, func(t *testing.T) {
			r := newPageCommandRepository()
			if failure == "delete" {
				r.failSourceID = 31
			} else if failure == "notification" {
				r.notifyErr = errors.New("notification failed")
			}
			original, sources := r.page, r.sources
			s, _ := NewDocumentService(r)
			value, err := s.ClearSources(context.Background(), biz.Actor{ID: 88}, ClearSourcesCommand{PageID: 11, Sources: []SourceExpectation{{ID: 31}, {ID: 32}}})
			if failure != "success" {
				if err == nil || r.sourceWrites != 2 || r.commits != 0 || len(r.events) != 0 || !reflect.DeepEqual(r.page, original) || !reflect.DeepEqual(r.sources, sources) {
					t.Fatal("failed clear partly committed the page or its notification", value, err)
				}
				return
			}
			if err != nil || r.commits != 1 || r.actorID != 88 || !reflect.DeepEqual(value.RemovedIDs, []int64{32, 31}) || !reflect.DeepEqual(r.page, original) || len(r.sources) != 0 {
				t.Fatal("clear did not delete every live row in one transaction", value, r.page, r.sources, err)
			}
			if !reflect.DeepEqual(r.events, []biz.Event{{ProjectID: 2, ObjectID: 11, Kind: "page"}}) {
				t.Fatal("clear did not publish one page invalidation", r.events)
			}
			if _, err := s.ClearSources(context.Background(), biz.Actor{ID: 88}, ClearSourcesCommand{PageID: 11}); err != nil || len(r.events) != 0 {
				t.Fatal("clearing an empty page published a redundant notification", err, r.events)
			}
		})
	}
}

func TestClearSourcesWithoutPageIdentityIsRejected(t *testing.T) {
	r := newPageCommandRepository()
	original, sources := r.page, r.sources
	s, _ := NewDocumentService(r)
	_, err := s.ClearSources(context.Background(), biz.Actor{ID: 88}, ClearSourcesCommand{Sources: []SourceExpectation{{ID: 31}}})
	var failure *biz.Error
	if !errors.As(err, &failure) || failure.Code != biz.CodeInvalid || r.commits != 0 || !reflect.DeepEqual(r.page, original) || !reflect.DeepEqual(r.sources, sources) {
		t.Fatal("clear without a page entered the transaction", err)
	}
}
