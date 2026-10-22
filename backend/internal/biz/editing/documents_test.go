package editing

import (
	"context"
	"errors"
	"poncis/backend/internal/biz"
	"reflect"
	"strings"
	"testing"
)

func TestPageDisplayNameUsesCharacterLimitAndPhysicalNameKeepsByteLimit(t *testing.T) {
	for _, character := range []string{"a", "中", "🙂"} {
		t.Run(character, func(t *testing.T) {
			page := Page{Name: "page.jpg", DisplayName: strings.Repeat(character, 255), Kind: "image"}
			if err := page.Validate(); err != nil {
				t.Fatal("valid display name rejected", err)
			}
			page.DisplayName += character
			if err := page.Validate(); err == nil {
				t.Fatal("oversized display name accepted")
			}
		})
	}
	if err := (Page{Name: strings.Repeat("中", 85), DisplayName: "图片", Kind: "image"}).Validate(); err != nil {
		t.Fatal("255-byte filename rejected", err)
	}
	if err := (Page{Name: strings.Repeat("中", 86), DisplayName: "图片", Kind: "image"}).Validate(); err == nil {
		t.Fatal("258-byte physical filename accepted")
	}
}

func TestCommentLengthCountsUnicodeCharacters(t *testing.T) {
	for _, character := range []string{"a", "中", "🙂"} {
		if err := validateComment(strings.Repeat(character, 10000)); err != nil {
			t.Fatal("valid Unicode comment rejected", character, err)
		}
		if err := validateComment(strings.Repeat(character, 10001)); err == nil {
			t.Fatal("oversized comment accepted", character)
		}
	}
	if err := validateComment(" \r\n\t"); err == nil {
		t.Fatal("blank comment accepted")
	}
}

type documentRepository struct {
	Repository
	page       Page
	notifyErr  error
	operations []string
	commits    int
	deleted    bool
	archived   bool
	pageCount  int
	pageErr    error
}

type documentTransaction struct {
	Writer
	repository *documentRepository
	page       Page
	deleted    bool
}

func (r *documentRepository) Page(context.Context, int64) (Page, error) { return r.page, nil }
func (r *documentRepository) PageDetails(ctx context.Context, id int64) (PageDetails, error) {
	sources, err := r.PageSources(ctx, id)
	return PageDetails{Page: r.page, Sources: sources}, err
}

func (r *documentRepository) Within(ctx context.Context, _ int64, run func(Writer) error) error {
	r.operations = append(r.operations, "begin")
	w := &documentTransaction{repository: r, page: r.page}
	if err := run(w); err != nil {
		return err
	}
	r.page, r.deleted = w.page, w.deleted
	r.commits++
	return nil
}

func (w *documentTransaction) LockChapter(context.Context, int64) (bool, error) {
	w.repository.operations = append(w.repository.operations, "chapter")
	return w.repository.archived, nil
}

func (w *documentTransaction) LockPage(context.Context, int64) (PageState, error) {
	w.repository.operations = append(w.repository.operations, "page")
	return PageState{Page: w.page, ProjectArchived: w.repository.archived}, nil
}
func (w *documentTransaction) PageCount(context.Context, int64) (int, error) {
	w.repository.operations = append(w.repository.operations, "page count")
	return w.repository.pageCount, w.repository.pageErr
}

func (w *documentTransaction) CreatePage(_ context.Context, in PageDraft) (Page, error) {
	w.page = Page{ID: 11, ProjectID: in.ProjectID, Name: in.Name, DisplayName: in.DisplayName, Kind: in.Kind, OrderKey: in.OrderKey}
	return w.page, nil
}

func (w *documentTransaction) StorePage(_ context.Context, in Page) (Page, error) {
	w.page = in
	return in, nil
}

func (w *documentTransaction) DeletePage(context.Context, Page) error {
	w.repository.operations = append(w.repository.operations, "delete")
	w.deleted = true
	return nil
}

func (w *documentTransaction) Notify(context.Context, int64, int64, string) error {
	w.repository.operations = append(w.repository.operations, "notify")
	return w.repository.notifyErr
}

func TestCreatePageAcceptsOnlyTranslatableKinds(t *testing.T) {
	for _, kind := range []string{"image", "text", "attachment", "folder"} {
		t.Run(kind, func(t *testing.T) {
			repository := &documentRepository{}
			service, err := NewService(repository)
			if err != nil {
				t.Fatal(err)
			}
			value, err := service.CreatePage(context.Background(), biz.Actor{ID: 1}, PageDraft{ProjectID: 2, Name: "page.JPG", DisplayName: "ignored", Kind: kind})
			if kind == "attachment" || kind == "folder" {
				var failure *biz.Error
				if !errors.As(err, &failure) || failure.Code != biz.CodeInvalid || len(repository.operations) != 0 {
					t.Fatalf("non-page kind accepted or entered a transaction: %v, %v", err, repository.operations)
				}
				return
			}
			if err != nil || value.Kind != kind || value.Name != "page.JPG" || value.DisplayName != "page" || repository.commits != 1 {
				t.Fatalf("page was not created: %+v, %v", value, err)
			}
		})
	}
}

func TestCreateFilePageCapacityIsCheckedInsideTheProjectLock(t *testing.T) {
	queryFailure := errors.New("page count unavailable")
	for _, row := range []struct {
		name, kind string
		count      int
		err        error
		blocked    bool
	}{
		{"last image", "image", 255, nil, false},
		{"full image", "image", 256, nil, true},
		{"full text", "text", 256, nil, true},
		{"count unavailable", "text", 0, queryFailure, true},
	} {
		t.Run(row.name, func(t *testing.T) {
			repository := &documentRepository{pageCount: row.count, pageErr: row.err}
			service, _ := NewService(repository)
			_, err := service.CreatePage(context.Background(), biz.Actor{ID: 1}, PageDraft{ProjectID: 2, Name: "page.txt", Kind: row.kind})
			if row.blocked {
				if err == nil || repository.commits != 0 || repository.page.ID != 0 || !reflect.DeepEqual(repository.operations, []string{"begin", "chapter", "page count"}) {
					t.Fatal("rejected page was created or capacity was checked outside the lock", err, repository)
				}
				if row.err != nil && !errors.Is(err, row.err) {
					t.Fatal("page count failure was lost", err)
				}
				return
			}
			if err != nil || repository.commits != 1 {
				t.Fatal("valid page was rejected", err, repository)
			}
			if !reflect.DeepEqual(repository.operations, []string{"begin", "chapter", "page count", "notify"}) {
				t.Fatal("page capacity or notification order changed", repository.operations)
			}
		})
	}
}

func TestPageRenamePreservesPhysicalNameAndIdentity(t *testing.T) {
	for _, name := range []string{"new.page", "原稿/封面\\修订", ".", ".."} {
		t.Run(name, func(t *testing.T) {
			repository := &documentRepository{page: Page{ID: 11, ProjectID: 2, Name: "old.txt", DisplayName: "old", Kind: "text", OrderKey: 3}}
			service, err := NewService(repository)
			if err != nil {
				t.Fatal(err)
			}
			value, err := service.EditPage(context.Background(), biz.Actor{ID: 1}, PageEdit{ID: 11, DisplayName: &name})
			if err != nil || value.Name != "old.txt" || value.DisplayName != name || value.ID != 11 || value.ProjectID != 2 || value.OrderKey != 3 {
				t.Fatalf("rename altered page identity: %+v, %v", value, err)
			}
		})
	}
}

func TestPageNameAndDisplayNameKeepTheirOwnValidation(t *testing.T) {
	for _, name := range []string{".", "..", "原稿/封面", "原稿\\封面"} {
		if err := (Page{Name: name, DisplayName: "封面", Kind: "image"}).Validate(); err == nil {
			t.Fatal("physical filename accepted path syntax", name)
		}
	}
	for _, displayName := range []string{"", " \t ", "封面\x00", "封面\n修订", "封面\r修订"} {
		if err := (Page{Name: "page.jpg", DisplayName: displayName, Kind: "image"}).Validate(); err == nil {
			t.Fatal("display name accepted blank or multiline text", displayName)
		}
	}
}

func TestArchivedChapterRefusesCreateAndRenameButAllowsPageDeletion(t *testing.T) {
	for _, action := range []string{"create", "rename", "delete"} {
		t.Run(action, func(t *testing.T) {
			repository := &documentRepository{archived: true, page: Page{ID: 11, ProjectID: 2, Name: "old.txt", Kind: "text"}}
			service, err := NewService(repository)
			if err != nil {
				t.Fatal(err)
			}
			switch action {
			case "create":
				_, err = service.CreatePage(context.Background(), biz.Actor{ID: 1}, PageDraft{ProjectID: 2, Name: "new.txt", Kind: "text"})
			case "rename":
				name := "new.txt"
				_, err = service.EditPage(context.Background(), biz.Actor{ID: 1}, PageEdit{ID: 11, DisplayName: &name})
			case "delete":
				err = service.DeletePage(context.Background(), biz.Actor{ID: 1}, PageDelete{ID: 11})
				if err != nil || !repository.deleted || repository.commits != 1 {
					t.Fatal("archived project lost explicit page cleanup", err, repository.operations)
				}
				return
			}
			var failure *biz.Error
			if !errors.As(err, &failure) || failure.Code != biz.CodeConflict || repository.commits != 0 {
				t.Fatal("archived project accepted a page change", err, repository.operations)
			}
		})
	}
}

func TestPageDeletionCommitsAsOneCommandAndRollsBack(t *testing.T) {
	finalFailure := errors.New("notification failed")
	for _, row := range []struct {
		name   string
		notify error
	}{
		{"delete", nil},
		{"notification rollback", finalFailure},
	} {
		t.Run(row.name, func(t *testing.T) {
			repository := &documentRepository{page: Page{ID: 11, ProjectID: 2, Kind: "image"}, notifyErr: row.notify}
			service, err := NewService(repository)
			if err != nil {
				t.Fatal(err)
			}
			err = service.DeletePage(context.Background(), biz.Actor{ID: 1}, PageDelete{ID: 11})
			if !errors.Is(err, row.notify) {
				t.Fatalf("wanted %v, got %v", row.notify, err)
			}
			if err != nil {
				if repository.deleted || repository.commits != 0 || !reflect.DeepEqual(repository.operations, []string{"begin", "chapter", "page", "delete", "notify"}) {
					t.Fatal("failed deletion changed the page", repository)
				}
				return
			}
			if !repository.deleted || repository.commits != 1 || !reflect.DeepEqual(repository.operations, []string{"begin", "chapter", "page", "delete", "notify"}) {
				t.Fatalf("deletion or lock order incorrect: %+v", repository)
			}
		})
	}
}

type pageCommandRepository struct {
	Repository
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
	Writer
	repository *pageCommandRepository
	page       PageState
	sources    map[int64]Source
	events     []biz.Event
}

func (r *pageCommandRepository) Within(ctx context.Context, actorID int64, run func(Writer) error) error {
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
			s, _ := NewService(r)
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
			s, _ := NewService(r)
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
			s, _ := NewService(r)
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
	s, _ := NewService(r)
	_, err := s.ClearSources(context.Background(), biz.Actor{ID: 88}, ClearSourcesCommand{Sources: []SourceExpectation{{ID: 31}}})
	var failure *biz.Error
	if !errors.As(err, &failure) || failure.Code != biz.CodeInvalid || r.commits != 0 || !reflect.DeepEqual(r.page, original) || !reflect.DeepEqual(r.sources, sources) {
		t.Fatal("clear without a page entered the transaction", err)
	}
}
