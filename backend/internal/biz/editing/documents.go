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

type Page struct {
	ID          int64
	ProjectID   int64
	Name        string
	DisplayName string
	Kind        string
	AssetID     *int64
	OrderKey    int64
}
type Comment struct {
	ID        int64
	SourceID  int64
	ProjectID int64
	Content   string
	UserID    *int64
	CreatedAt time.Time
	Version   int64
}
type PageDetails struct {
	Page    Page
	Sources []Source
}
type PageState struct {
	Page            Page
	ProjectArchived bool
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
	RequiredCount   int
	TranslatedCount int
	ProofreadCount  int
}
type ProgressQuery struct {
	ProjectID int64
	PageID    *int64
}
type PageDraft struct {
	ProjectID   int64
	Name        string
	DisplayName string
	Kind        string
	OrderKey    int64
}
type PageEdit struct {
	ID          int64
	DisplayName *string
	OrderKey    *int64
}
type PageDelete struct {
	ID int64
}

type SourceExpectation struct {
	ID int64
}
type ClearSourcesCommand struct {
	PageID  int64
	Sources []SourceExpectation
}
type ClearedSources struct {
	RemovedIDs []int64
}
type SourceDraft struct {
	PageID int64
	Source Source
}
type CommentDraft struct {
	SourceID int64
	Content  string
}
type CommentEdit struct {
	ID              int64
	Content         string
	ExpectedVersion int64
	Remove          bool
}

type DocumentReader interface {
	PageDetails(context.Context, int64) (PageDetails, error)
	Source(context.Context, int64) (Source, error)
	Pages(context.Context, int64) ([]Page, error)
	Page(context.Context, int64) (Page, error)
	PageSources(context.Context, int64) ([]Source, error)
	Comments(context.Context, int64) ([]Comment, error)
	Comment(context.Context, int64) (Comment, error)
	Progress(context.Context, ProgressQuery) (Progress, error)
}
type DocumentWriter interface {
	SourceWriter
	SourceCreator
	LockChapter(context.Context, int64) (bool, error)
	LockPageState(context.Context, int64) (PageState, error)
	Asset(context.Context, int64, int64) (AssetReference, error)
	PageCount(context.Context, int64) (int, error)
	CreatePage(context.Context, PageDraft) (Page, error)
	StorePage(context.Context, Page) (Page, error)
	DeletePage(context.Context, Page) error
	ReplacePageAsset(context.Context, PageState, AssetReference) (Page, error)
	PageSources(context.Context, int64) ([]Source, error)
	LockComment(context.Context, int64) (Comment, error)
	CreateComment(context.Context, Source, string, int64) (Comment, error)
	StoreComment(context.Context, Comment, bool) (Comment, error)
}

// SourceCreator is the page-structure port used by human and automated additions.
type SourceCreator interface {
	PageSources(context.Context, int64) ([]Source, error)
	SetSourceOrder(context.Context, int64, []int64) error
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
	state, err := w.LockPage(ctx, in.PageID)
	if err != nil {
		return Source{}, err
	}
	if err = state.Writable(); err != nil {
		return Source{}, err
	}
	if state.Page.Kind != "image" && state.Page.Kind != "text" {
		return Source{}, &biz.Error{Code: biz.CodeInvalid, Message: "Page is not translatable"}
	}
	next := in.Source
	next.ID = 0
	next.ProjectID = state.Page.ProjectID
	next.PageID = state.Page.ID
	next.Requirement = DerivedRequirement(state.Page.Kind, next.Raw)
	if err = next.Validate(); err != nil {
		return Source{}, err
	}
	next = next.withRoundedPosition()
	current, err := w.PageSources(ctx, state.Page.ID)
	if err != nil {
		return Source{}, err
	}
	requested := next.Order
	if requested < 0 || requested > int64(len(current)+1) {
		return Source{}, invalidSourceOrder()
	}
	next.Order = int64(len(current) + 1)
	value, err := w.CreateSource(ctx, state, next)
	if err != nil {
		return Source{}, err
	}
	positions := map[int64]int64{}
	if requested > 0 {
		positions[value.ID] = requested
	}
	layout, err := ArrangeSources(append(current, value), positions)
	if err != nil {
		return Source{}, err
	}
	if err = w.SetSourceOrder(ctx, state.Page.ID, sourceIDs(layout)); err != nil {
		return Source{}, err
	}
	for _, source := range layout {
		if source.ID == value.ID {
			value.Order = source.Order
			break
		}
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
func (f Page) Validate() error {
	if !biz.ValidPageName(f.Name) {
		return &biz.Error{Code: biz.CodeInvalid, Message: "Invalid file name"}
	}
	if strings.TrimSpace(f.DisplayName) == "" || utf8.RuneCountInString(f.DisplayName) > 255 || strings.ContainsAny(f.DisplayName, "\x00\r\n") {
		return &biz.Error{Code: biz.CodeInvalid, Message: "Invalid display name"}
	}
	if f.Kind != "image" && f.Kind != "text" {
		return &biz.Error{Code: biz.CodeInvalid, Message: "Invalid file kind"}
	}
	return nil
}

// Writable reports whether this page still accepts original text. The remaining archive decision is
// the file's own state (project status is checked separately).
func (p PageState) Writable() error {
	if p.ProjectArchived {
		return &biz.Error{Code: biz.CodeConflict, Message: "Project is archived"}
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
func (s *DocumentService) Files(ctx context.Context, projectID int64) ([]Page, error) {
	values, err := s.repository.Pages(ctx, projectID)
	if err != nil {
		return nil, err
	}
	if values == nil {
		return []Page{}, nil
	}
	return values, nil
}

func (s *DocumentService) Page(ctx context.Context, id int64) (Page, error) {
	return s.repository.Page(ctx, id)
}

// PageDetails publishes one page and its live lines.
func (s *DocumentService) PageDetails(ctx context.Context, id int64) (PageDetails, error) {
	return s.repository.PageDetails(ctx, id)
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

// Progress counts the chapter's required lines once the optional page is confirmed to belong to
// that chapter.
func (s *DocumentService) Progress(ctx context.Context, in ProgressQuery) (Progress, error) {
	if in.PageID != nil {
		file, err := s.repository.Page(ctx, *in.PageID)
		if err != nil {
			return Progress{}, err
		}
		if file.ProjectID != in.ProjectID {
			return Progress{}, &biz.Error{Code: biz.CodeInvalid, Message: "Page belongs to another project"}
		}
	}
	return s.repository.Progress(ctx, in)
}

// CreateFile adds one flat document to the chapter; projects do not expose folders.
func (s *DocumentService) CreateFile(ctx context.Context, actor biz.Actor, in PageDraft) (Page, error) {
	if in.Kind != "image" && in.Kind != "text" {
		return Page{}, &biz.Error{Code: biz.CodeInvalid, Message: "Page kind must be image or text"}
	}
	in.DisplayName = biz.FileDisplayName(in.Name)
	draft := Page{ProjectID: in.ProjectID, Name: in.Name, DisplayName: in.DisplayName, Kind: in.Kind, OrderKey: in.OrderKey}
	if err := draft.Validate(); err != nil {
		return Page{}, err
	}
	var created Page
	err := s.repository.WithinDocument(ctx, actor.ID, func(w DocumentWriter) error {
		archived, err := w.LockChapter(ctx, in.ProjectID)
		if err != nil {
			return err
		}
		if archived {
			return &biz.Error{Code: biz.CodeConflict, Message: "Project is archived"}
		}
		count, err := w.PageCount(ctx, in.ProjectID)
		if err != nil {
			return err
		}
		if count >= biz.MaxProjectPages {
			return &biz.Error{Code: biz.CodeConflict, Message: "每个项目最多包含 256 个页面，请删除不需要的页面或上传到其他项目。"}
		}
		value, err := w.CreatePage(ctx, in)
		if err != nil {
			return err
		}
		if err = w.Notify(ctx, in.ProjectID, value.ID, "page"); err != nil {
			return err
		}
		created = value
		return nil
	})
	if err != nil {
		return Page{}, err
	}
	return created, nil
}

// EditFile changes a document's display name and order, preserving its physical filename.
// The chapter is locked before the file;
// directory moves and per-file archival are not document commands.
func (s *DocumentService) EditFile(ctx context.Context, actor biz.Actor, in PageEdit) (Page, error) {
	known, err := s.repository.Page(ctx, in.ID)
	if err != nil {
		return Page{}, err
	}
	var stored Page
	err = s.repository.WithinDocument(ctx, actor.ID, func(w DocumentWriter) error {
		if _, err := w.LockChapter(ctx, known.ProjectID); err != nil {
			return err
		}
		state, err := w.LockPageState(ctx, in.ID)
		if err != nil {
			return err
		}
		if err := state.Writable(); err != nil {
			return err
		}
		current := state.Page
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
		value, err := w.StorePage(ctx, next)
		if err != nil {
			return err
		}
		if err = w.Notify(ctx, known.ProjectID, value.ID, "page"); err != nil {
			return err
		}
		stored = value
		return nil
	})
	if err != nil {
		return Page{}, err
	}
	return stored, nil
}

// DeleteFile removes a page and its dependent records in one transaction. It never turns a
// single-page action into recursive directory deletion.
func (s *DocumentService) DeleteFile(ctx context.Context, actor biz.Actor, in PageDelete) error {
	known, err := s.repository.Page(ctx, in.ID)
	if err != nil {
		return err
	}
	return s.repository.WithinDocument(ctx, actor.ID, func(w DocumentWriter) error {
		if _, err := w.LockChapter(ctx, known.ProjectID); err != nil {
			return err
		}
		state, err := w.LockPageState(ctx, in.ID)
		if err != nil {
			return err
		}
		current := state.Page
		if err := w.DeletePage(ctx, current); err != nil {
			return err
		}
		return w.Notify(ctx, current.ProjectID, current.ID, "page")
	})
}

// ClearSources verifies the complete captured page before removing its source set.
// The page and its remaining entries stay; even an empty page succeeds.
func (s *DocumentService) ClearSources(ctx context.Context, actor biz.Actor, in ClearSourcesCommand) (ClearedSources, error) {
	if in.PageID <= 0 {
		return ClearedSources{}, &biz.Error{Code: biz.CodeInvalid, Message: "page_id required"}
	}
	expected := make(map[int64]bool, len(in.Sources))
	for _, source := range in.Sources {
		if source.ID <= 0 || expected[source.ID] {
			return ClearedSources{}, &biz.Error{Code: biz.CodeInvalid, Message: "Each source requires a unique ID"}
		}
		expected[source.ID] = true
	}
	cleared := ClearedSources{RemovedIDs: []int64{}}
	err := s.repository.WithinDocument(ctx, actor.ID, func(w DocumentWriter) error {
		page, err := w.LockPage(ctx, in.PageID)
		if err != nil {
			return err
		}
		if err := page.Writable(); err != nil {
			return err
		}
		if page.Page.Kind != "image" && page.Page.Kind != "text" {
			return &biz.Error{Code: biz.CodeInvalid, Message: "Page is not translatable"}
		}
		sources, err := w.PageSources(ctx, in.PageID)
		if err != nil {
			return err
		}
		if len(sources) != len(expected) {
			return &biz.Error{Code: biz.CodeConflict, Message: "Source set changed"}
		}
		for _, source := range sources {
			if !expected[source.ID] {
				return &biz.Error{Code: biz.CodeConflict, Message: "Source set changed"}
			}
		}
		// A deterministic reverse display order also fixes the removal receipt order.
		sort.Slice(sources, func(i, j int) bool {
			if sources[i].Order == sources[j].Order {
				return sources[i].ID > sources[j].ID
			}
			return sources[i].Order > sources[j].Order
		})
		for _, source := range sources {
			if err := w.DeleteSource(ctx, source); err != nil {
				return err
			}
			if err := w.Notify(ctx, source.ProjectID, source.ID, "page"); err != nil {
				return err
			}
			cleared.RemovedIDs = append(cleared.RemovedIDs, source.ID)
		}
		return nil
	})
	if err != nil {
		return ClearedSources{}, err
	}
	return cleared, nil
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
		value, err := w.CreateComment(ctx, page.Source, in.Content, actor.ID)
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
		return Comment{}, &biz.Error{Code: biz.CodeInvalid, Message: "page_id required"}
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

// DeleteSource removes one original line and everything owned by it in one transaction. The HTTP
// entry has already authorized source editing once; this command only checks the page's live state.
// Persistence deletes the owned records; this command settles the surviving order and publishes
// its edit notification in the same transaction.
func (s *DocumentService) DeleteSource(ctx context.Context, actor biz.Actor, id int64) error {
	if id <= 0 {
		return &biz.Error{Code: biz.CodeInvalid, Message: "source_id is required"}
	}
	return s.repository.WithinDocument(ctx, actor.ID, func(w DocumentWriter) error {
		page, err := w.LoadSource(ctx, id)
		if err != nil {
			return err
		}
		if err = page.Writable(); err != nil {
			return err
		}
		if err = w.DeleteSource(ctx, page.Source); err != nil {
			return err
		}
		remaining, err := w.PageSources(ctx, page.Source.PageID)
		if err != nil {
			return err
		}
		layout, err := ArrangeSources(remaining, nil)
		if err != nil {
			return err
		}
		if err = w.SetSourceOrder(ctx, page.Source.PageID, sourceIDs(layout)); err != nil {
			return err
		}
		return w.Notify(ctx, page.Source.ProjectID, page.Source.ID, "page")
	})
}
