package editing

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"poncis/backend/internal/biz"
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
	DocumentRepository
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
	DocumentWriter
	repository *documentRepository
	page       Page
	deleted    bool
}

func (r *documentRepository) Page(context.Context, int64) (Page, error) { return r.page, nil }
func (r *documentRepository) PageDetails(ctx context.Context, id int64) (PageDetails, error) {
	sources, err := r.PageSources(ctx, id)
	return PageDetails{Page: r.page, Sources: sources}, err
}

func (r *documentRepository) WithinDocument(ctx context.Context, _ int64, run func(DocumentWriter) error) error {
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

func (w *documentTransaction) LockPageState(context.Context, int64) (PageState, error) {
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
			service, err := NewDocumentService(repository)
			if err != nil {
				t.Fatal(err)
			}
			value, err := service.CreateFile(context.Background(), biz.Actor{ID: 1}, PageDraft{ProjectID: 2, Name: "page.JPG", DisplayName: "ignored", Kind: kind})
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
			service, _ := NewDocumentService(repository)
			_, err := service.CreateFile(context.Background(), biz.Actor{ID: 1}, PageDraft{ProjectID: 2, Name: "page.txt", Kind: row.kind})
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
			service, err := NewDocumentService(repository)
			if err != nil {
				t.Fatal(err)
			}
			value, err := service.EditFile(context.Background(), biz.Actor{ID: 1}, PageEdit{ID: 11, DisplayName: &name})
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
			service, err := NewDocumentService(repository)
			if err != nil {
				t.Fatal(err)
			}
			switch action {
			case "create":
				_, err = service.CreateFile(context.Background(), biz.Actor{ID: 1}, PageDraft{ProjectID: 2, Name: "new.txt", Kind: "text"})
			case "rename":
				name := "new.txt"
				_, err = service.EditFile(context.Background(), biz.Actor{ID: 1}, PageEdit{ID: 11, DisplayName: &name})
			case "delete":
				err = service.DeleteFile(context.Background(), biz.Actor{ID: 1}, PageDelete{ID: 11})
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
			service, err := NewDocumentService(repository)
			if err != nil {
				t.Fatal(err)
			}
			err = service.DeleteFile(context.Background(), biz.Actor{ID: 1}, PageDelete{ID: 11})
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
