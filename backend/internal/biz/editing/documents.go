package editing

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"poncis/backend/internal/biz"
)

type File struct {
	ID              int64
	ProjectID       int64
	Name            string
	DisplayName     string
	Kind            string
	ParentID        *int64
	ActiveVersionID *int64
	OrderKey        int64
	Version         int64
	Archived        bool
}
type FileVersion struct {
	ID                int64
	FileID            int64
	ProjectID         int64
	VersionNo         int
	PreviousVersionID *int64
	AssetID           *int64
	SourceSetVersion  int64
	NoText            bool
	CreatedAt         *time.Time
}
type Comment struct {
	ID        int64
	SourceID  int64
	ProjectID int64
	Content   string
	TargetID  *int64
	UserID    *int64
	CreatedAt time.Time
	UpdatedAt time.Time
	Version   int64
}
type FileDetails struct {
	File     File
	Versions []FileVersion
	Sources  []Source
}
type VersionDetails struct {
	Version FileVersion
	Sources []Source
}
type FileState struct {
	File              File
	AncestorsArchived bool
}
type PageState struct {
	FileState
	Version FileVersion
}
type AssetReference struct {
	ID          int64
	ProjectID   int64
	Name        string
	Status      string
	AccessState string
	Purpose     string
}
type Progress struct {
	RequiredCount           int
	TranslatedCount         int
	SelectedCount           int
	PendingRecognitionCount int
}
type ProgressQuery struct {
	ProjectID int64
	TargetID  int64
	FileID    *int64
}
type FileDraft struct {
	ProjectID   int64
	Name        string
	DisplayName string
	Kind        string
	OrderKey    int64
}
type FileEdit struct {
	ID              int64
	ExpectedVersion int64
	DisplayName     *string
	OrderKey        *int64
}
type FileDelete struct {
	ID              int64
	ExpectedVersion int64
}
type VersionDraft struct {
	FileID          int64
	AssetID         *int64
	ExpectedVersion int64
}
type ImageReplacement struct {
	FileID          int64
	AssetID         int64
	ExpectedVersion int64
}

type SourceExpectation struct {
	ID              int64
	ExpectedVersion int64
}
type ClearSourcesCommand struct {
	VersionID       int64
	ExpectedVersion int64
	Sources         []SourceExpectation
}
type ClearedSources struct {
	RemovedIDs       []int64
	SourceSetVersion int64
}
type Activation struct {
	FileID          int64
	VersionID       int64
	ExpectedVersion int64
}
type NoTextCommand struct {
	VersionID       int64
	NoText          bool
	ExpectedVersion int64
}
type SourceDraft struct {
	VersionID int64
	Source    Source
}
type CommentDraft struct {
	SourceID int64
	Content  string
	TargetID *int64
}
type CommentEdit struct {
	ID              int64
	Content         string
	ExpectedVersion int64
	Remove          bool
}

type DocumentReader interface {
	Source(context.Context, int64) (Source, error)
	Files(context.Context, int64) ([]File, error)
	File(context.Context, int64) (File, error)
	Versions(context.Context, int64) ([]FileVersion, error)
	FileVersion(context.Context, int64) (FileVersion, error)
	VersionSources(context.Context, int64, bool) ([]Source, error)
	Comments(context.Context, int64) ([]Comment, error)
	Comment(context.Context, int64) (Comment, error)
	TargetProject(context.Context, int64) (int64, error)
	Progress(context.Context, ProgressQuery) (Progress, error)
}
type DocumentWriter interface {
	SourceWriter
	SourceCreator
	LockChapter(context.Context, int64) (bool, error)
	LockFile(context.Context, int64) (FileState, error)
	Asset(context.Context, int64, int64) (AssetReference, error)
	HasVersion(context.Context, int64, int64) (bool, error)
	HasRequired(context.Context, int64) (bool, error)
	PageCount(context.Context, int64) (int, error)
	CreateFile(context.Context, FileDraft) (File, error)
	StoreFile(context.Context, File) (File, error)
	HasChildren(context.Context, int64) (bool, error)
	DeleteFile(context.Context, File) error
	ActivateVersion(context.Context, File, int64) (File, error)
	CreateVersion(context.Context, File, *int64) (FileVersion, error)
	ReplacePageImage(context.Context, PageState, AssetReference) (FileVersion, error)
	PageSources(context.Context, int64) ([]Source, error)
	BumpSourceSetVersion(context.Context, FileVersion) (FileVersion, error)
	StoreNoText(context.Context, FileVersion, bool) (FileVersion, error)
	TargetProject(context.Context, int64) (int64, error)
	LockComment(context.Context, int64) (Comment, error)
	CreateComment(context.Context, Source, string, *int64, int64) (Comment, error)
	StoreComment(context.Context, Comment, bool) (Comment, error)
}

// SourceCreator is the page-structure port used by human and automated additions.
type SourceCreator interface {
	LockPage(context.Context, int64) (PageState, error)
	CreateSource(context.Context, PageState, Source) (Source, error)
	Notify(context.Context, int64, int64, string) error
}
type DocumentRepository interface {
	DocumentReader
	WithinDocument(context.Context, int64, func(DocumentWriter) error) error
}
type DocumentService struct{ repository DocumentRepository }

// AddSource is the shared command for human and admitted model submissions in one actual transaction.
// The line's identity and page come from the locked state, never from the caller.
func AddSource(ctx context.Context, w SourceCreator, in SourceDraft) (Source, error) {
	state, err := w.LockPage(ctx, in.VersionID)
	if err != nil {
		return Source{}, err
	}
	if err = state.Writable(); err != nil {
		return Source{}, err
	}
	if state.File.Kind != "image" && state.File.Kind != "text" {
		return Source{}, &biz.Error{Code: biz.CodeInvalid, Message: "File is not translatable"}
	}
	next := in.Source
	next.ID = 0
	next.ProjectID = state.File.ProjectID
	next.FileVersionID = state.Version.ID
	if next.Requirement == "" {
		next.Requirement = "required"
		if state.File.Kind == "text" && strings.TrimSpace(next.Content) == "" {
			next.Requirement = "separator"
		}
	}
	if err = next.Validate(state.File.Kind); err != nil {
		return Source{}, err
	}
	value, err := w.CreateSource(ctx, state, next)
	if err != nil {
		return Source{}, err
	}
	if err = w.Notify(ctx, value.ProjectID, value.ID, "source"); err != nil {
		return Source{}, err
	}
	return value, nil
}

func NewDocumentService(repository DocumentRepository) (*DocumentService, error) {
	if repository == nil {
		return nil, errors.New("editing documents require a repository")
	}
	return &DocumentService{repository: repository}, nil
}

// Validate keeps the physical filename and editable display label separate.
func (f File) Validate() error {
	if strings.TrimSpace(f.Name) == "" || len(f.Name) > 255 || f.Name == "." || f.Name == ".." || strings.ContainsAny(f.Name, "/\\\x00\r\n") {
		return &biz.Error{Code: biz.CodeInvalid, Message: "Invalid file name"}
	}
	if strings.TrimSpace(f.DisplayName) == "" || utf8.RuneCountInString(f.DisplayName) > 255 || strings.ContainsAny(f.DisplayName, "\x00\r\n") {
		return &biz.Error{Code: biz.CodeInvalid, Message: "Invalid display name"}
	}
	if f.Kind != "folder" && f.Kind != "image" && f.Kind != "text" && f.Kind != "attachment" {
		return &biz.Error{Code: biz.CodeInvalid, Message: "Invalid file kind"}
	}
	return nil
}

// Writable reports whether this page still accepts original text: neither the file nor a containing
// folder may be archived, and the page must be the file's active version.
func (p PageState) Writable() error {
	if err := p.FileState.Writable(); err != nil {
		return err
	}
	if p.File.ActiveVersionID == nil || *p.File.ActiveVersionID != p.Version.ID {
		return &biz.Error{Code: biz.CodeConflict, Message: "Original file version is no longer active"}
	}
	return nil
}

func (s FileState) Writable() error {
	if s.File.Archived || s.AncestorsArchived {
		return &biz.Error{Code: biz.CodeConflict, Message: "File or containing folder is archived"}
	}
	return nil
}

func validateComment(content string) error {
	if strings.TrimSpace(content) == "" || utf8.RuneCountInString(content) > 10000 {
		return &biz.Error{Code: biz.CodeInvalid, Message: "Comment must contain 1 to 10000 characters"}
	}
	return nil
}

// Files lists the chapter's nodes; the ordering belongs to persistence.
func (s *DocumentService) Files(ctx context.Context, projectID int64) ([]File, error) {
	values, err := s.repository.Files(ctx, projectID)
	if err != nil {
		return nil, err
	}
	if values == nil {
		return []File{}, nil
	}
	return values, nil
}

func (s *DocumentService) File(ctx context.Context, id int64) (File, error) {
	return s.repository.File(ctx, id)
}

// FileDetails publishes the node, its versions and the live lines of its current page.
func (s *DocumentService) FileDetails(ctx context.Context, id int64) (FileDetails, error) {
	file, err := s.repository.File(ctx, id)
	if err != nil {
		return FileDetails{}, err
	}
	versions, err := s.repository.Versions(ctx, file.ID)
	if err != nil {
		return FileDetails{}, err
	}
	if versions == nil {
		versions = []FileVersion{}
	}
	sources := []Source{}
	if file.ActiveVersionID != nil {
		values, err := s.repository.VersionSources(ctx, *file.ActiveVersionID, false)
		if err != nil {
			return FileDetails{}, err
		}
		if values != nil {
			sources = values
		}
	}
	return FileDetails{File: file, Versions: versions, Sources: sources}, nil
}

// VersionDetails publishes one historical page with all of its lines, archived ones included.
func (s *DocumentService) VersionDetails(ctx context.Context, id int64) (VersionDetails, error) {
	version, err := s.repository.FileVersion(ctx, id)
	if err != nil {
		return VersionDetails{}, err
	}
	sources, err := s.repository.VersionSources(ctx, version.ID, true)
	if err != nil {
		return VersionDetails{}, err
	}
	if sources == nil {
		sources = []Source{}
	}
	return VersionDetails{Version: version, Sources: sources}, nil
}

// Comments lists the notes of one original line; the line itself must exist.
func (s *DocumentService) Comments(ctx context.Context, sourceID int64) ([]Comment, error) {
	if _, err := s.repository.Source(ctx, sourceID); err != nil {
		return nil, err
	}
	values, err := s.repository.Comments(ctx, sourceID)
	if err != nil {
		return nil, err
	}
	if values == nil {
		return []Comment{}, nil
	}
	return values, nil
}

func (s *DocumentService) Comment(ctx context.Context, id int64) (Comment, error) {
	return s.repository.Comment(ctx, id)
}

// Progress counts the chapter's required lines once the target and the optional scope file are
// confirmed to belong to that chapter.
func (s *DocumentService) Progress(ctx context.Context, in ProgressQuery) (Progress, error) {
	owner, err := s.repository.TargetProject(ctx, in.TargetID)
	if err != nil {
		return Progress{}, err
	}
	if owner != in.ProjectID {
		return Progress{}, &biz.Error{Code: biz.CodeInvalid, Message: "Target belongs to another project"}
	}
	if in.FileID != nil {
		file, err := s.repository.File(ctx, *in.FileID)
		if err != nil {
			return Progress{}, err
		}
		if file.ProjectID != in.ProjectID {
			return Progress{}, &biz.Error{Code: biz.CodeInvalid, Message: "File belongs to another project"}
		}
	}
	return s.repository.Progress(ctx, in)
}

// CreateFile adds one flat document to the chapter; projects do not expose folders.
func (s *DocumentService) CreateFile(ctx context.Context, actor biz.Actor, in FileDraft) (File, error) {
	if in.Kind != "image" && in.Kind != "text" && in.Kind != "attachment" {
		return File{}, &biz.Error{Code: biz.CodeInvalid, Message: "File kind must be image, text or attachment"}
	}
	in.DisplayName = biz.FileDisplayName(in.Name, in.Kind)
	draft := File{ProjectID: in.ProjectID, Name: in.Name, DisplayName: in.DisplayName, Kind: in.Kind, OrderKey: in.OrderKey}
	if err := draft.Validate(); err != nil {
		return File{}, err
	}
	var created File
	err := s.repository.WithinDocument(ctx, actor.ID, func(w DocumentWriter) error {
		archived, err := w.LockChapter(ctx, in.ProjectID)
		if err != nil {
			return err
		}
		if archived {
			return &biz.Error{Code: biz.CodeConflict, Message: "Project is archived"}
		}
		if in.Kind == "image" || in.Kind == "text" {
			count, err := w.PageCount(ctx, in.ProjectID)
			if err != nil {
				return err
			}
			if count >= biz.MaxProjectPages {
				return &biz.Error{Code: biz.CodeConflict, Message: "每个项目最多包含 256 个页面，请删除不需要的页面或上传到其他项目。"}
			}
		}
		value, err := w.CreateFile(ctx, in)
		if err != nil {
			return err
		}
		if err = w.Notify(ctx, in.ProjectID, value.ID, "file"); err != nil {
			return err
		}
		created = value
		return nil
	})
	if err != nil {
		return File{}, err
	}
	return created, nil
}

// EditFile changes a document's display name and order, preserving its physical filename.
// The chapter is locked before the file;
// directory moves and per-file archival are not document commands.
func (s *DocumentService) EditFile(ctx context.Context, actor biz.Actor, in FileEdit) (File, error) {
	if in.ExpectedVersion < 1 {
		return File{}, &biz.Error{Code: biz.CodeInvalid, Message: "expected_version required"}
	}
	known, err := s.repository.File(ctx, in.ID)
	if err != nil {
		return File{}, err
	}
	var stored File
	err = s.repository.WithinDocument(ctx, actor.ID, func(w DocumentWriter) error {
		if _, err := w.LockChapter(ctx, known.ProjectID); err != nil {
			return err
		}
		state, err := w.LockFile(ctx, in.ID)
		if err != nil {
			return err
		}
		if err := state.Writable(); err != nil {
			return err
		}
		current := state.File
		if current.Version != in.ExpectedVersion {
			return &biz.Error{Code: biz.CodeConflict, Message: "File version changed"}
		}
		next := current
		if in.DisplayName != nil {
			next.DisplayName = *in.DisplayName
		}
		if in.OrderKey != nil {
			next.OrderKey = *in.OrderKey
		}
		if err := next.Validate(); err != nil {
			return err
		}
		value, err := w.StoreFile(ctx, next)
		if err != nil {
			return err
		}
		if err = w.Notify(ctx, known.ProjectID, value.ID, "file"); err != nil {
			return err
		}
		stored = value
		return nil
	})
	if err != nil {
		return File{}, err
	}
	return stored, nil
}

// DeleteFile removes a page and its dependent records in one transaction. A folder must be empty:
// this command never turns a single-node action into a recursive directory deletion.
func (s *DocumentService) DeleteFile(ctx context.Context, actor biz.Actor, in FileDelete) error {
	if in.ExpectedVersion < 1 {
		return &biz.Error{Code: biz.CodeInvalid, Message: "expected_version required"}
	}
	known, err := s.repository.File(ctx, in.ID)
	if err != nil {
		return err
	}
	return s.repository.WithinDocument(ctx, actor.ID, func(w DocumentWriter) error {
		if _, err := w.LockChapter(ctx, known.ProjectID); err != nil {
			return err
		}
		state, err := w.LockFile(ctx, in.ID)
		if err != nil {
			return err
		}
		current := state.File
		if current.Version != in.ExpectedVersion {
			return &biz.Error{Code: biz.CodeConflict, Message: "File version changed"}
		}
		children, err := w.HasChildren(ctx, current.ID)
		if err != nil {
			return err
		}
		if children {
			return &biz.Error{Code: biz.CodeConflict, Message: "Folder must be empty before deletion"}
		}
		if err := w.DeleteFile(ctx, current); err != nil {
			return err
		}
		return w.Notify(ctx, current.ProjectID, current.ID, "file")
	})
}

// NewVersion opens a new page of one file. An archived file or folder refuses it, and an asset must
// be ready, open and made for this file kind in the same chapter.
func (s *DocumentService) NewVersion(ctx context.Context, actor biz.Actor, in VersionDraft) (FileVersion, error) {
	if in.ExpectedVersion < 1 {
		return FileVersion{}, &biz.Error{Code: biz.CodeInvalid, Message: "expected_version required"}
	}
	var created FileVersion
	err := s.repository.WithinDocument(ctx, actor.ID, func(w DocumentWriter) error {
		state, err := w.LockFile(ctx, in.FileID)
		if err != nil {
			return err
		}
		current := state.File
		if err := state.Writable(); err != nil {
			return err
		}
		if current.Kind == "folder" {
			return &biz.Error{Code: biz.CodeInvalid, Message: "File does not accept versions"}
		}
		if current.Version != in.ExpectedVersion {
			return &biz.Error{Code: biz.CodeConflict, Message: "File version changed"}
		}
		if in.AssetID != nil {
			asset, err := w.Asset(ctx, current.ProjectID, *in.AssetID)
			if err != nil {
				return err
			}
			purpose := map[string]string{"image": "source_image", "text": "source_text", "attachment": "attachment"}[current.Kind]
			if asset.Status != "ready" || asset.AccessState != "open" || asset.Purpose != purpose {
				return &biz.Error{Code: biz.CodeInvalid, Message: "Asset must be ready and accessible"}
			}
		}
		value, err := w.CreateVersion(ctx, current, in.AssetID)
		if err != nil {
			return err
		}
		if err = w.Notify(ctx, current.ProjectID, current.ID, "file"); err != nil {
			return err
		}
		created = value
		return nil
	})
	if err != nil {
		return FileVersion{}, err
	}
	return created, nil
}

// ReplaceImage changes the active page's image while preserving its originals and dependent edits.
func (s *DocumentService) ReplaceImage(ctx context.Context, actor biz.Actor, in ImageReplacement) (FileVersion, error) {
	if in.FileID <= 0 || in.AssetID <= 0 || in.ExpectedVersion < 1 {
		return FileVersion{}, &biz.Error{Code: biz.CodeInvalid, Message: "asset_id and expected_version required"}
	}
	var stored FileVersion
	err := s.repository.WithinDocument(ctx, actor.ID, func(w DocumentWriter) error {
		state, err := w.LockFile(ctx, in.FileID)
		if err != nil {
			return err
		}
		if err := state.Writable(); err != nil {
			return err
		}
		if state.File.Kind != "image" {
			return &biz.Error{Code: biz.CodeInvalid, Message: "Only an image page can replace its image"}
		}
		if state.File.Version != in.ExpectedVersion {
			return &biz.Error{Code: biz.CodeConflict, Message: "File version changed"}
		}
		if state.File.ActiveVersionID == nil {
			return &biz.Error{Code: biz.CodeConflict, Message: "File has no active page"}
		}
		page, err := w.LockPage(ctx, *state.File.ActiveVersionID)
		if err != nil {
			return err
		}
		if err := page.Writable(); err != nil {
			return err
		}
		asset, err := w.Asset(ctx, state.File.ProjectID, in.AssetID)
		if err != nil {
			return err
		}
		if asset.Status != "ready" || asset.AccessState != "open" || asset.Purpose != "source_image" {
			return &biz.Error{Code: biz.CodeInvalid, Message: "Asset must be a ready and accessible source image"}
		}
		value, err := w.ReplacePageImage(ctx, page, asset)
		if err != nil {
			return err
		}
		if err = w.Notify(ctx, page.File.ProjectID, page.File.ID, "file"); err != nil {
			return err
		}
		stored = value
		return nil
	})
	if err != nil {
		return FileVersion{}, err
	}
	return stored, nil
}

// ClearSources verifies the complete captured page before archiving through the single-line command.
// Rows and their histories remain available; even an empty page advances its revision.
func (s *DocumentService) ClearSources(ctx context.Context, actor biz.Actor, in ClearSourcesCommand) (ClearedSources, error) {
	if in.VersionID <= 0 || in.ExpectedVersion < 1 {
		return ClearedSources{}, &biz.Error{Code: biz.CodeInvalid, Message: "expected_version required"}
	}
	expected := make(map[int64]int64, len(in.Sources))
	for _, source := range in.Sources {
		if source.ID <= 0 || source.ExpectedVersion < 1 || expected[source.ID] != 0 {
			return ClearedSources{}, &biz.Error{Code: biz.CodeInvalid, Message: "Each source requires a unique ID and expected_version"}
		}
		expected[source.ID] = source.ExpectedVersion
	}
	cleared := ClearedSources{RemovedIDs: []int64{}}
	err := s.repository.WithinDocument(ctx, actor.ID, func(w DocumentWriter) error {
		page, err := w.LockPage(ctx, in.VersionID)
		if err != nil {
			return err
		}
		if err := page.Writable(); err != nil {
			return err
		}
		if page.File.Kind != "image" && page.File.Kind != "text" {
			return &biz.Error{Code: biz.CodeInvalid, Message: "File is not translatable"}
		}
		if page.Version.SourceSetVersion != in.ExpectedVersion {
			return &biz.Error{Code: biz.CodeConflict, Message: "Source set changed"}
		}
		sources, err := w.PageSources(ctx, in.VersionID)
		if err != nil {
			return err
		}
		if len(sources) != len(expected) {
			return &biz.Error{Code: biz.CodeConflict, Message: "Source set changed"}
		}
		for _, source := range sources {
			if expected[source.ID] != source.Version {
				return &biz.Error{Code: biz.CodeConflict, Message: "Source version changed"}
			}
		}
		sort.Slice(sources, func(i, j int) bool {
			if sources[i].OrderKey == sources[j].OrderKey {
				return sources[i].ID > sources[j].ID
			}
			return sources[i].OrderKey > sources[j].OrderKey
		})
		for _, source := range sources {
			// Archiving compacts order and may revise other rows of a sparse old page. All original
			// revisions were checked under locks above; use this transaction's current revision now.
			live, err := w.LoadSource(ctx, source.ID)
			if err != nil {
				return err
			}
			if _, err := EditSource(ctx, w, EditSourceCommand{ID: source.ID, Patch: SourcePatch{ExpectedVersion: live.Source.Version, Archived: new(true)}}); err != nil {
				return err
			}
			cleared.RemovedIDs = append(cleared.RemovedIDs, source.ID)
		}
		if len(sources) == 0 {
			value, err := w.BumpSourceSetVersion(ctx, page.Version)
			if err != nil {
				return err
			}
			if err = w.Notify(ctx, value.ProjectID, value.ID, "file"); err != nil {
				return err
			}
			cleared.SourceSetVersion = value.SourceSetVersion
		} else {
			current, err := w.LockPage(ctx, in.VersionID)
			if err != nil {
				return err
			}
			cleared.SourceSetVersion = current.Version.SourceSetVersion
		}
		return nil
	})
	if err != nil {
		return ClearedSources{}, err
	}
	return cleared, nil
}

// Activate makes one existing version of a file its active page. Nothing is copied.
func (s *DocumentService) Activate(ctx context.Context, actor biz.Actor, in Activation) (File, error) {
	if in.ExpectedVersion < 1 {
		return File{}, &biz.Error{Code: biz.CodeInvalid, Message: "expected_version required"}
	}
	var stored File
	err := s.repository.WithinDocument(ctx, actor.ID, func(w DocumentWriter) error {
		state, err := w.LockFile(ctx, in.FileID)
		if err != nil {
			return err
		}
		current := state.File
		if err := state.Writable(); err != nil {
			return err
		}
		if current.Kind == "folder" {
			return &biz.Error{Code: biz.CodeInvalid, Message: "File cannot be activated"}
		}
		if current.Version != in.ExpectedVersion {
			return &biz.Error{Code: biz.CodeConflict, Message: "File version changed"}
		}
		exists, err := w.HasVersion(ctx, in.FileID, in.VersionID)
		if err != nil {
			return err
		}
		if !exists {
			return &biz.Error{Code: biz.CodeInvalid, Message: "Version does not belong to this file"}
		}
		// Persistence restores the active asset's physical filename while preserving the display name.
		value, err := w.ActivateVersion(ctx, current, in.VersionID)
		if err != nil {
			return err
		}
		if err = w.Notify(ctx, current.ProjectID, value.ID, "file"); err != nil {
			return err
		}
		stored = value
		return nil
	})
	if err != nil {
		return File{}, err
	}
	return stored, nil
}

// SetNoText keeps the compatible page flag: the page must be writable, the expected source-set
// version must match, and a page that still has required lines cannot be declared empty.
func (s *DocumentService) SetNoText(ctx context.Context, actor biz.Actor, in NoTextCommand) (FileVersion, error) {
	if in.ExpectedVersion < 1 {
		return FileVersion{}, &biz.Error{Code: biz.CodeInvalid, Message: "expected_version required"}
	}
	var stored FileVersion
	err := s.repository.WithinDocument(ctx, actor.ID, func(w DocumentWriter) error {
		state, err := w.LockPage(ctx, in.VersionID)
		if err != nil {
			return err
		}
		if err = state.Writable(); err != nil {
			return err
		}
		if state.Version.SourceSetVersion != in.ExpectedVersion {
			return &biz.Error{Code: biz.CodeConflict, Message: "Source set changed"}
		}
		if in.NoText {
			required, err := w.HasRequired(ctx, in.VersionID)
			if err != nil {
				return err
			}
			if required {
				return &biz.Error{Code: biz.CodeInvalid, Message: "Page still has required sources"}
			}
		}
		value, err := w.StoreNoText(ctx, state.Version, in.NoText)
		if err != nil {
			return err
		}
		if err = w.Notify(ctx, value.ProjectID, value.ID, "file"); err != nil {
			return err
		}
		stored = value
		return nil
	})
	if err != nil {
		return FileVersion{}, err
	}
	return stored, nil
}

// AddSource adds one original line to a writable page through the shared command.
func (s *DocumentService) AddSource(ctx context.Context, actor biz.Actor, in SourceDraft) (Source, error) {
	var created Source
	err := s.repository.WithinDocument(ctx, actor.ID, func(w DocumentWriter) error {
		value, err := AddSource(ctx, w, in)
		if err != nil {
			return err
		}
		created = value
		return nil
	})
	if err != nil {
		return Source{}, err
	}
	return created, nil
}

// AddComment writes a note on a live original line; an optional target must belong to the same
// chapter. The author is the session account.
func (s *DocumentService) AddComment(ctx context.Context, actor biz.Actor, in CommentDraft) (Comment, error) {
	if err := validateComment(in.Content); err != nil {
		return Comment{}, err
	}
	var created Comment
	err := s.repository.WithinDocument(ctx, actor.ID, func(w DocumentWriter) error {
		page, err := w.LoadSource(ctx, in.SourceID)
		if err != nil {
			return err
		}
		if err := page.Writable(); err != nil {
			return err
		}
		if in.TargetID != nil {
			owner, err := w.TargetProject(ctx, *in.TargetID)
			if err != nil {
				return err
			}
			if owner != page.Source.ProjectID {
				return &biz.Error{Code: biz.CodeInvalid, Message: "Target belongs to another project"}
			}
		}
		value, err := w.CreateComment(ctx, page.Source, in.Content, in.TargetID, actor.ID)
		if err != nil {
			return err
		}
		if err = w.Notify(ctx, value.ProjectID, value.ID, "comment"); err != nil {
			return err
		}
		created = value
		return nil
	})
	if err != nil {
		return Comment{}, err
	}
	return created, nil
}

// Ownership and its corresponding capability are decided at entry; the command checks versions/state.
// The comment to change is the one the entry already resolved, so ownership never follows content.
func (s *DocumentService) EditComment(ctx context.Context, actor biz.Actor, known Comment, in CommentEdit) (Comment, error) {
	if in.ExpectedVersion < 1 {
		return Comment{}, &biz.Error{Code: biz.CodeInvalid, Message: "expected_version required"}
	}
	if !in.Remove {
		if err := validateComment(in.Content); err != nil {
			return Comment{}, err
		}
	}
	var stored Comment
	err := s.repository.WithinDocument(ctx, actor.ID, func(w DocumentWriter) error {
		// The page of the note is checked exactly like a new note: an archived line, an archived file
		// or a page that is no longer current refuses the change. The source is locked first and the
		// comment second, in the same transaction, with no second identity or ownership query.
		page, err := w.LoadSource(ctx, known.SourceID)
		if err != nil {
			return err
		}
		if err := page.Writable(); err != nil {
			return err
		}
		current, err := w.LockComment(ctx, in.ID)
		if err != nil {
			return err
		}
		if current.Version != in.ExpectedVersion {
			return &biz.Error{Code: biz.CodeConflict, Message: "Comment version changed"}
		}
		next := current
		if !in.Remove {
			next.Content = in.Content
		}
		value, err := w.StoreComment(ctx, next, in.Remove)
		if err != nil {
			return err
		}
		if err = w.Notify(ctx, known.ProjectID, known.SourceID, "comment"); err != nil {
			return err
		}
		stored = value
		return nil
	})
	if err != nil {
		return Comment{}, err
	}
	return stored, nil
}
