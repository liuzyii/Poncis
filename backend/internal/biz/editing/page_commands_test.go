package editing

import (
	"context"
	"errors"
	"reflect"
	"sort"
	"testing"

	"poncis/backend/internal/biz"
)

type pageCommandRepository struct {
	DocumentRepository
	page           PageState
	asset          AssetReference
	sources        map[int64]Source
	notifyErr      error
	failSourceID   int64
	commits        int
	imageWrites    int
	sourceWrites   int
	revisionWrites int
	actorID        int64
}

type pageCommandWriter struct {
	DocumentWriter
	repository *pageCommandRepository
	page       PageState
	sources    map[int64]Source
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
	r.commits++
	return nil
}

func (w *pageCommandWriter) LockFile(context.Context, int64) (FileState, error) {
	return w.page.FileState, nil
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
func (w *pageCommandWriter) ReplacePageImage(_ context.Context, _ PageState, asset AssetReference) (FileVersion, error) {
	w.repository.imageWrites++
	w.page.File.Name, w.page.File.Version = asset.Name, w.page.File.Version+1
	w.page.Version.AssetID = new(asset.ID)
	w.page.Version.SourceSetVersion++
	return w.page.Version, nil
}
func (w *pageCommandWriter) PageSources(context.Context, int64) ([]Source, error) {
	values := []Source{}
	for _, source := range w.sources {
		if !source.Archived {
			values = append(values, source)
		}
	}
	return values, nil
}
func (w *pageCommandWriter) LoadSource(_ context.Context, id int64) (SourcePage, error) {
	return SourcePage{Source: w.sources[id], Kind: w.page.File.Kind, FileArchived: w.page.File.Archived || w.page.AncestorsArchived,
		CurrentVersion: w.page.File.ActiveVersionID != nil && *w.page.File.ActiveVersionID == w.page.Version.ID}, nil
}
func (w *pageCommandWriter) StoreSource(_ context.Context, change SourceChange) (Source, error) {
	w.repository.sourceWrites++
	if change.Value.ID == w.repository.failSourceID {
		return Source{}, errors.New("source history write failed")
	}
	stored := change.Value
	stored.Version++
	w.sources[stored.ID] = stored
	if change.Structural {
		w.page.Version.SourceSetVersion++
	}
	// The real single-row archive compacts and revises other live rows. Reproduce that effect so
	// sparse/duplicate reading order proves clear uses its transaction's latest row revisions.
	if change.CompactOrder {
		live := []Source{}
		for _, source := range w.sources {
			if !source.Archived {
				live = append(live, source)
			}
		}
		sort.Slice(live, func(i, j int) bool {
			if live[i].OrderKey == live[j].OrderKey {
				return live[i].ID < live[j].ID
			}
			return live[i].OrderKey < live[j].OrderKey
		})
		for i, source := range live {
			if source.OrderKey != int64(i+1) {
				source.OrderKey, source.Version = int64(i+1), source.Version+1
				w.sources[source.ID] = source
			}
		}
	}
	return stored, nil
}
func (w *pageCommandWriter) BumpSourceSetVersion(context.Context, FileVersion) (FileVersion, error) {
	w.repository.revisionWrites++
	w.page.Version.SourceSetVersion++
	return w.page.Version, nil
}
func (w *pageCommandWriter) Notify(context.Context, int64, int64, string) error {
	return w.repository.notifyErr
}

func newPageCommandRepository() *pageCommandRepository {
	return &pageCommandRepository{
		page: PageState{FileState: FileState{File: File{ID: 11, ProjectID: 2, Name: "old.jpg", DisplayName: "我的页面", Kind: "image", Version: 3, ActiveVersionID: new(int64(22))}},
			Version: FileVersion{ID: 22, FileID: 11, ProjectID: 2, VersionNo: 2, PreviousVersionID: new(int64(21)), AssetID: new(int64(9)), SourceSetVersion: 5}},
		asset: AssetReference{ID: 7, ProjectID: 2, Name: "replacement.png", Status: "ready", AccessState: "open", Purpose: "source_image"},
		sources: map[int64]Source{
			31: {ID: 31, ProjectID: 2, FileVersionID: 22, OrderKey: 1, Content: "原文一", Version: 3, TextVersion: 2, Requirement: "required"},
			32: {ID: 32, ProjectID: 2, FileVersionID: 22, OrderKey: 2, Content: "原文二", Version: 4, TextVersion: 2, Requirement: "required"},
			33: {ID: 33, ProjectID: 2, FileVersionID: 22, OrderKey: 3, Content: "历史原文", Version: 2, TextVersion: 1, Requirement: "required", Archived: true},
		},
	}
}

func TestReplaceImageKeepsPageAndOriginalsOrRollsBack(t *testing.T) {
	for _, row := range []struct {
		name   string
		change func(*pageCommandRepository, *ImageReplacement)
		code   biz.Code
	}{
		{"replace", func(*pageCommandRepository, *ImageReplacement) {}, ""},
		{"stale file", func(_ *pageCommandRepository, in *ImageReplacement) { in.ExpectedVersion = 2 }, biz.CodeConflict},
		{"missing asset", func(_ *pageCommandRepository, in *ImageReplacement) { in.AssetID = 0 }, biz.CodeInvalid},
		{"wrong kind", func(r *pageCommandRepository, _ *ImageReplacement) { r.page.File.Kind = "text" }, biz.CodeInvalid},
		{"archived parent", func(r *pageCommandRepository, _ *ImageReplacement) { r.page.AncestorsArchived = true }, biz.CodeConflict},
		{"no current page", func(r *pageCommandRepository, _ *ImageReplacement) { r.page.File.ActiveVersionID = nil }, biz.CodeConflict},
		{"foreign asset", func(r *pageCommandRepository, _ *ImageReplacement) { r.asset.ProjectID = 4 }, biz.CodeNotFound},
		{"asset not ready", func(r *pageCommandRepository, _ *ImageReplacement) { r.asset.Status = "pending" }, biz.CodeInvalid},
		{"asset inaccessible", func(r *pageCommandRepository, _ *ImageReplacement) { r.asset.AccessState = "blocked" }, biz.CodeInvalid},
		{"not original image", func(r *pageCommandRepository, _ *ImageReplacement) { r.asset.Purpose = "attachment" }, biz.CodeInvalid},
		{"notification rollback", func(r *pageCommandRepository, _ *ImageReplacement) { r.notifyErr = errors.New("notification failed") }, ""},
	} {
		t.Run(row.name, func(t *testing.T) {
			r := newPageCommandRepository()
			in := ImageReplacement{FileID: 11, AssetID: 7, ExpectedVersion: 3}
			row.change(r, &in)
			original, sources := r.page, r.sources
			s, _ := NewDocumentService(r)
			value, err := s.ReplaceImage(context.Background(), biz.Actor{ID: 88}, in)
			if row.code != "" {
				var failure *biz.Error
				if !errors.As(err, &failure) || failure.Code != row.code || r.imageWrites != 0 {
					t.Fatal("invalid replacement was written", err, r.imageWrites)
				}
			} else if !errors.Is(err, r.notifyErr) {
				t.Fatal(err)
			}
			if err != nil {
				if r.commits != 0 || !reflect.DeepEqual(r.page, original) || !reflect.DeepEqual(r.sources, sources) {
					t.Fatal("failed image replacement partly committed")
				}
				return
			}
			if r.commits != 1 || r.actorID != 88 || value.ID != original.Version.ID || value.VersionNo != original.Version.VersionNo || *value.PreviousVersionID != *original.Version.PreviousVersionID || *value.AssetID != 7 || value.SourceSetVersion != 6 || r.page.File.Version != 4 || r.page.File.Name != "replacement.png" || r.page.File.DisplayName != original.File.DisplayName || *r.page.File.ActiveVersionID != 22 || !reflect.DeepEqual(r.sources, sources) {
				t.Fatal("image replacement altered page identity or originals", value, r.page, r.sources)
			}
		})
	}
}

func TestClearSourcesValidatesEveryCapturedRowBeforeArchiving(t *testing.T) {
	for _, row := range []struct {
		name   string
		change func(*pageCommandRepository, *ClearSourcesCommand)
		code   biz.Code
	}{
		{"missing row", func(_ *pageCommandRepository, in *ClearSourcesCommand) { in.Sources = in.Sources[:1] }, biz.CodeConflict},
		{"foreign row", func(_ *pageCommandRepository, in *ClearSourcesCommand) { in.Sources[1].ID = 99 }, biz.CodeConflict},
		{"later row changed", func(_ *pageCommandRepository, in *ClearSourcesCommand) { in.Sources[1].ExpectedVersion = 2 }, biz.CodeConflict},
		{"duplicate row", func(_ *pageCommandRepository, in *ClearSourcesCommand) { in.Sources[1] = in.Sources[0] }, biz.CodeInvalid},
		{"missing revision", func(_ *pageCommandRepository, in *ClearSourcesCommand) { in.ExpectedVersion = 0 }, biz.CodeInvalid},
		{"stale page", func(_ *pageCommandRepository, in *ClearSourcesCommand) { in.ExpectedVersion = 4 }, biz.CodeConflict},
		{"archived file", func(r *pageCommandRepository, _ *ClearSourcesCommand) { r.page.File.Archived = true }, biz.CodeConflict},
		{"attachment page", func(r *pageCommandRepository, _ *ClearSourcesCommand) { r.page.File.Kind = "attachment" }, biz.CodeInvalid},
		{"historical page", func(r *pageCommandRepository, _ *ClearSourcesCommand) { r.page.File.ActiveVersionID = new(int64(21)) }, biz.CodeConflict},
	} {
		t.Run(row.name, func(t *testing.T) {
			r := newPageCommandRepository()
			in := ClearSourcesCommand{VersionID: 22, ExpectedVersion: 5, Sources: []SourceExpectation{{ID: 31, ExpectedVersion: 3}, {ID: 32, ExpectedVersion: 4}}}
			row.change(r, &in)
			s, _ := NewDocumentService(r)
			_, err := s.ClearSources(context.Background(), biz.Actor{ID: 88}, in)
			var failure *biz.Error
			if !errors.As(err, &failure) || failure.Code != row.code || r.commits != 0 || r.sourceWrites != 0 || r.revisionWrites != 0 {
				t.Fatal("invalid clear archived before validating the entire snapshot", err, r.commits, r.sourceWrites)
			}
		})
	}
}

func TestClearSourcesArchivesAtomicallyIncludingSparseOrder(t *testing.T) {
	for _, sparse := range []bool{false, true} {
		for _, fail := range []bool{false, true} {
			name := "dense"
			if sparse {
				name = "sparse duplicate"
			}
			if fail {
				name += " rollback"
			}
			t.Run(name, func(t *testing.T) {
				r := newPageCommandRepository()
				if sparse {
					for _, id := range []int64{31, 32} {
						source := r.sources[id]
						source.OrderKey = 10
						r.sources[id] = source
					}
				}
				if fail {
					r.failSourceID = 31
				}
				original, sources := r.page, r.sources
				s, _ := NewDocumentService(r)
				value, err := s.ClearSources(context.Background(), biz.Actor{ID: 88}, ClearSourcesCommand{VersionID: 22, ExpectedVersion: 5, Sources: []SourceExpectation{{ID: 31, ExpectedVersion: 3}, {ID: 32, ExpectedVersion: 4}}})
				if fail {
					if err == nil || r.sourceWrites != 2 || r.commits != 0 || !reflect.DeepEqual(r.page, original) || !reflect.DeepEqual(r.sources, sources) {
						t.Fatal("later archive failure partly cleared the page", value, err)
					}
					return
				}
				if err != nil || r.commits != 1 || r.actorID != 88 || !reflect.DeepEqual(value.RemovedIDs, []int64{32, 31}) || value.SourceSetVersion != 7 || r.page.Version.AssetID != original.Version.AssetID || r.page.File != original.File || !r.sources[31].Archived || !r.sources[32].Archived || !reflect.DeepEqual(r.sources[33], sources[33]) || r.sources[31].Content != sources[31].Content || r.sources[32].TextVersion != sources[32].TextVersion {
					t.Fatal("clear altered image/file/original contents or did not archive every live row", value, r.page, r.sources, err)
				}
			})
		}
	}
}

func TestClearEmptyPageStillInvalidatesCapturedAutomation(t *testing.T) {
	for _, fail := range []bool{false, true} {
		r := newPageCommandRepository()
		r.sources = map[int64]Source{33: r.sources[33]}
		if fail {
			r.notifyErr = errors.New("notification failed")
		}
		s, _ := NewDocumentService(r)
		value, err := s.ClearSources(context.Background(), biz.Actor{ID: 88}, ClearSourcesCommand{VersionID: 22, ExpectedVersion: 5, Sources: []SourceExpectation{}})
		if !errors.Is(err, r.notifyErr) || r.sourceWrites != 0 || r.revisionWrites != 1 {
			t.Fatal("empty clear did not advance only the page revision", value, err)
		}
		if fail {
			if r.commits != 0 || r.page.Version.SourceSetVersion != 5 {
				t.Fatal("failed empty clear changed the page")
			}
		} else if r.commits != 1 || value.RemovedIDs == nil || len(value.RemovedIDs) != 0 || value.SourceSetVersion != 6 || !r.sources[33].Archived {
			t.Fatal("empty clear was not an explicit successful revision", value)
		}
	}
}
