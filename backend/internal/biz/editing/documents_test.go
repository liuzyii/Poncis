package editing

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"poncis/backend/internal/biz"
)

func TestFileDisplayNameUsesCharacterLimitAndPhysicalNameKeepsByteLimit(t *testing.T) {
	for _, character := range []string{"a", "中", "🙂"} {
		t.Run(character, func(t *testing.T) {
			file := File{Name: "page.jpg", DisplayName: strings.Repeat(character, 255), Kind: "image"}
			if err := file.Validate(); err != nil {
				t.Fatal("valid display name rejected", err)
			}
			file.DisplayName += character
			if err := file.Validate(); err == nil {
				t.Fatal("oversized display name accepted")
			}
		})
	}
	if err := (File{Name: strings.Repeat("中", 85), DisplayName: "图片", Kind: "image"}).Validate(); err != nil {
		t.Fatal("255-byte filename rejected", err)
	}
	if err := (File{Name: strings.Repeat("中", 86), DisplayName: "图片", Kind: "image"}).Validate(); err == nil {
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
	file       File
	children   bool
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
	file       File
	deleted    bool
}

func (r *documentRepository) File(context.Context, int64) (File, error) { return r.file, nil }

func (r *documentRepository) WithinDocument(ctx context.Context, _ int64, run func(DocumentWriter) error) error {
	r.operations = append(r.operations, "begin")
	w := &documentTransaction{repository: r, file: r.file}
	if err := run(w); err != nil {
		return err
	}
	r.file, r.deleted = w.file, w.deleted
	r.commits++
	return nil
}

func (w *documentTransaction) LockChapter(context.Context, int64) (bool, error) {
	w.repository.operations = append(w.repository.operations, "chapter")
	return w.repository.archived, nil
}

func (w *documentTransaction) LockFile(context.Context, int64) (FileState, error) {
	w.repository.operations = append(w.repository.operations, "file")
	return FileState{File: w.file, AncestorsArchived: w.repository.archived}, nil
}
func (w *documentTransaction) PageCount(context.Context, int64) (int, error) {
	w.repository.operations = append(w.repository.operations, "page count")
	return w.repository.pageCount, w.repository.pageErr
}

func (w *documentTransaction) CreateFile(_ context.Context, in FileDraft) (File, error) {
	w.file = File{ID: 11, ProjectID: in.ProjectID, Name: in.Name, DisplayName: in.DisplayName, Kind: in.Kind, OrderKey: in.OrderKey, Version: 1}
	return w.file, nil
}

func (w *documentTransaction) StoreFile(_ context.Context, in File) (File, error) {
	in.Version++
	w.file = in
	return in, nil
}

func (w *documentTransaction) HasChildren(context.Context, int64) (bool, error) {
	return w.repository.children, nil
}

func (w *documentTransaction) DeleteFile(context.Context, File) error {
	w.repository.operations = append(w.repository.operations, "delete")
	w.deleted = true
	return nil
}

func (w *documentTransaction) Notify(context.Context, int64, int64, string) error {
	w.repository.operations = append(w.repository.operations, "notify")
	return w.repository.notifyErr
}

func TestCreateFilesAreFlatDocuments(t *testing.T) {
	for _, kind := range []string{"image", "text", "attachment", "folder"} {
		t.Run(kind, func(t *testing.T) {
			repository := &documentRepository{}
			service, err := NewDocumentService(repository)
			if err != nil {
				t.Fatal(err)
			}
			value, err := service.CreateFile(context.Background(), biz.Actor{ID: 1}, FileDraft{ProjectID: 2, Name: "page.JPG", DisplayName: "ignored", Kind: kind})
			if kind == "folder" {
				var failure *biz.Error
				if !errors.As(err, &failure) || failure.Code != biz.CodeInvalid || len(repository.operations) != 0 {
					t.Fatalf("folder accepted or entered a transaction: %v, %v", err, repository.operations)
				}
				return
			}
			if err != nil || value.ParentID != nil || value.Kind != kind || value.Name != "page.JPG" || value.DisplayName != "page" || repository.commits != 1 {
				t.Fatalf("flat document was not created: %+v, %v", value, err)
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
		{"attachment not a page", "attachment", 256, nil, false},
		{"count unavailable", "text", 0, queryFailure, true},
	} {
		t.Run(row.name, func(t *testing.T) {
			repository := &documentRepository{pageCount: row.count, pageErr: row.err}
			service, _ := NewDocumentService(repository)
			_, err := service.CreateFile(context.Background(), biz.Actor{ID: 1}, FileDraft{ProjectID: 2, Name: "page.txt", Kind: row.kind})
			if row.blocked {
				if err == nil || repository.commits != 0 || repository.file.ID != 0 || !reflect.DeepEqual(repository.operations, []string{"begin", "chapter", "page count"}) {
					t.Fatal("rejected page was created or capacity was checked outside the lock", err, repository)
				}
				if row.err != nil && !errors.Is(err, row.err) {
					t.Fatal("page count failure was lost", err)
				}
				return
			}
			if err != nil || repository.commits != 1 {
				t.Fatal("valid page or attachment was rejected", err, repository)
			}
			if row.kind == "attachment" && !reflect.DeepEqual(repository.operations, []string{"begin", "chapter", "notify"}) {
				t.Fatal("attachment incorrectly consumed page capacity", repository.operations)
			}
		})
	}
}

func TestFileRenamePreservesPageAndLegacyParent(t *testing.T) {
	for _, name := range []string{"new.page", "原稿/封面\\修订", ".", ".."} {
		t.Run(name, func(t *testing.T) {
			parent, page := int64(21), int64(22)
			repository := &documentRepository{file: File{ID: 11, ProjectID: 2, Name: "old.txt", DisplayName: "old", Kind: "text", ParentID: &parent, ActiveVersionID: &page, Version: 3}}
			service, err := NewDocumentService(repository)
			if err != nil {
				t.Fatal(err)
			}
			value, err := service.EditFile(context.Background(), biz.Actor{ID: 1}, FileEdit{ID: 11, ExpectedVersion: 3, DisplayName: &name})
			if err != nil || value.Name != "old.txt" || value.DisplayName != name || value.Version != 4 || value.ParentID == nil || *value.ParentID != parent || value.ActiveVersionID == nil || *value.ActiveVersionID != page {
				t.Fatalf("rename altered document references: %+v, %v", value, err)
			}
		})
	}
}

func TestFileNameAndDisplayNameKeepTheirOwnValidation(t *testing.T) {
	for _, name := range []string{".", "..", "原稿/封面", "原稿\\封面"} {
		if err := (File{Name: name, DisplayName: "封面", Kind: "image"}).Validate(); err == nil {
			t.Fatal("physical filename accepted path syntax", name)
		}
	}
	for _, displayName := range []string{"", " \t ", "封面\x00", "封面\n修订", "封面\r修订"} {
		if err := (File{Name: "page.jpg", DisplayName: displayName, Kind: "image"}).Validate(); err == nil {
			t.Fatal("display name accepted blank or multiline text", displayName)
		}
	}
}

func TestArchivedChapterRefusesCreateAndRenameButAllowsPageDeletion(t *testing.T) {
	for _, action := range []string{"create", "rename", "delete"} {
		t.Run(action, func(t *testing.T) {
			repository := &documentRepository{archived: true, file: File{ID: 11, ProjectID: 2, Name: "old.txt", Kind: "text", Version: 3}}
			service, err := NewDocumentService(repository)
			if err != nil {
				t.Fatal(err)
			}
			switch action {
			case "create":
				_, err = service.CreateFile(context.Background(), biz.Actor{ID: 1}, FileDraft{ProjectID: 2, Name: "new.txt", Kind: "text"})
			case "rename":
				name := "new.txt"
				_, err = service.EditFile(context.Background(), biz.Actor{ID: 1}, FileEdit{ID: 11, ExpectedVersion: 3, DisplayName: &name})
			case "delete":
				err = service.DeleteFile(context.Background(), biz.Actor{ID: 1}, FileDelete{ID: 11, ExpectedVersion: 3})
				if err != nil || !repository.deleted || repository.commits != 1 {
					t.Fatal("archived project lost explicit page cleanup", err, repository.operations)
				}
				return
			}
			var failure *biz.Error
			if !errors.As(err, &failure) || failure.Code != biz.CodeConflict || repository.commits != 0 {
				t.Fatal("archived project accepted a document change", err, repository.operations)
			}
		})
	}
}

func TestFileDeletionRequiresRevisionAndCommitsAsOneCommand(t *testing.T) {
	finalFailure := errors.New("notification failed")
	for _, row := range []struct {
		name     string
		expected int64
		children bool
		notify   error
		code     biz.Code
	}{
		{"delete", 3, false, nil, ""},
		{"missing revision", 0, false, nil, biz.CodeInvalid},
		{"stale revision", 2, false, nil, biz.CodeConflict},
		{"nonempty legacy folder", 3, true, nil, biz.CodeConflict},
		{"notification rollback", 3, false, finalFailure, ""},
	} {
		t.Run(row.name, func(t *testing.T) {
			repository := &documentRepository{file: File{ID: 11, ProjectID: 2, Kind: "image", Version: 3}, children: row.children, notifyErr: row.notify}
			service, err := NewDocumentService(repository)
			if err != nil {
				t.Fatal(err)
			}
			err = service.DeleteFile(context.Background(), biz.Actor{ID: 1}, FileDelete{ID: 11, ExpectedVersion: row.expected})
			if row.code != "" {
				var failure *biz.Error
				if !errors.As(err, &failure) || failure.Code != row.code {
					t.Fatalf("wanted %s, got %v", row.code, err)
				}
			} else if !errors.Is(err, row.notify) {
				t.Fatalf("wanted %v, got %v", row.notify, err)
			}
			if err != nil {
				if repository.deleted || repository.commits != 0 {
					t.Fatal("failed deletion changed the document")
				}
				return
			}
			if !repository.deleted || repository.commits != 1 || !reflect.DeepEqual(repository.operations, []string{"begin", "chapter", "file", "delete", "notify"}) {
				t.Fatalf("deletion or lock order incorrect: %+v", repository)
			}
		})
	}
}
