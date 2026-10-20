package delivery

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/tasks"
)

type ExportTask struct {
	tasks.Base
	ScopePageID     *int64
	Mode            string
	Format          string
	ArtifactAssetID *int64
}

func (t ExportTask) Metadata() tasks.Metadata {
	t.Base.Kind = tasks.KindExport
	return t.Base
}

func (t ExportTask) Actions(ctx tasks.ActionContext) tasks.Actions {
	p := ctx.Access.Projects[t.ProjectID]
	return t.Base.Evaluate(ctx, p.Read && p.Export, p.Read && p.Export)
}

var _ tasks.Task = ExportTask{}

type ExportInput struct {
	ScopePageID *int64 `json:"scope_page_id,omitempty,string"`
	Mode        string `json:"mode"`
	Format      string `json:"format"`
}
type Warning struct {
	SourceID int64  `json:"source_id,string"`
	Kind     string `json:"kind"`
}
type ExportSource struct {
	DisplayOrder int      `json:"display_order,omitempty"`
	Requirement  string   `json:"requirement"`
	SourceID     int64    `json:"source_id,string"`
	Content      string   `json:"content"`
	X            *float64 `json:"x"`
	Y            *float64 `json:"y"`
	PositionType *string  `json:"position_type"`
}
type ExportPage struct {
	PageID      int64          `json:"page_id,string"`
	DisplayName string         `json:"display_name,omitempty"`
	Path        string         `json:"path"`
	Kind        string         `json:"kind"`
	AssetID     *int64         `json:"asset_id,string"`
	ObjectRef   *ObjectRef     `json:"object_ref,omitempty"`
	Sources     []ExportSource `json:"sources"`
}
type SnapshotProject struct {
	ID              int64  `json:"id,string"`
	Name            string `json:"name"`
	Description     string `json:"description"`
	SourceLanguage  string `json:"source_language"`
	CollectionLabel string `json:"collection_label"`
	Status          string `json:"status"`
	TargetLanguage  string `json:"target_language"`
}
type Snapshot struct {
	ID        int64           `json:"id,string"`
	Version   int             `json:"version"`
	Project   SnapshotProject `json:"project"`
	Mode      string          `json:"mode"`
	CreatedAt time.Time       `json:"created_at"`
	Pages     []ExportPage    `json:"pages"`
	Warnings  []Warning       `json:"warnings"`
	// Output keeps the accepted task's path even if the configured output prefix changes later.
	Output *ObjectRef `json:"output,omitempty"`
}
type ExportRecord struct {
	Task     ExportTask
	Snapshot Snapshot
}
type Artifact struct {
	Name        string
	ContentType string
	Checksum    string
	Size        int64
	Location    ObjectRef
}
type ExportWriter interface {
	tasks.Recorder
	AssetReader
	Freeze(context.Context, int64, ExportInput) (Snapshot, error)
	CreateExport(context.Context, int64, int64, ExportInput, Snapshot) (ExportTask, error)
	// RetryExport admits an independent attempt and queues it in this transaction.
	RetryExport(context.Context, ExportRecord, int64, Snapshot) (ExportTask, error)
	EnqueueExport(context.Context, int64) error
	EnqueueExportCleanup(context.Context, int64, ObjectRef) error
	LockExport(context.Context, int64) (ExportRecord, error)
	LockProject(context.Context, int64) error
	CancelExport(context.Context, ExportTask) (ExportTask, error)
	CompleteExport(context.Context, ExportTask, Artifact) (ExportTask, error)
	RemoveExportArtifact(context.Context, ExportTask) error
}
type ExportRepository interface {
	AssetReader
	Export(context.Context, int64) (ExportRecord, error)
	WithinExport(context.Context, int64, func(ExportWriter) error) error
	ClaimExport(context.Context, int64) (ExportRecord, bool, error)
	FailExport(context.Context, int64, string, ObjectRef) error
	ListExports(context.Context, ExportListQuery) (biz.PageResult[ExportListItem], error)
	// The callback uses a scoped repository while an execution lock is held; no network I/O is inside a SQL transaction.
	WithinExportExecution(context.Context, int64, func(ExportRepository) error) error
}
type ExportService struct {
	repository ExportRepository
	store      ExportStore
	buffer     ArtifactBufferFactory
	options    AssetOptions
}

// ArtifactBuffer holds a generated artifact until it can be published. Its implementation
// owns the temporary storage; Close releases it even when the task cannot finish.
type ArtifactBuffer interface {
	io.ReadWriteSeeker
	io.Closer
}

type ArtifactBufferFactory func() (ArtifactBuffer, error)

// ErrExportYield means another execution still owns this project/format slot.
var ErrExportYield = errors.New("export execution slot is busy")

const exportStorageUnavailable = "导出存储服务尚未配置，请联系管理员检查存储配置后重试。"

// ExportStore exposes packaging originals, publishing an artifact and removing its physical object.
type ExportStore interface {
	Open(context.Context, ObjectRef) (io.ReadCloser, error)
	Stat(context.Context, ObjectRef) (ObjectMetadata, error)
	Put(context.Context, ObjectRef, io.Reader, PutMetadata) (ObjectMetadata, error)
	// Delete succeeds when the object is already absent.
	Delete(context.Context, ObjectRef) error
}

func NewExportService(repository ExportRepository, store ExportStore, buffer ArtifactBufferFactory, options AssetOptions) (*ExportService, error) {
	if repository == nil || buffer == nil {
		return nil, errors.New("export service requires a repository and artifact buffer")
	}
	// A missing store is answered per call as unavailable, so assembly can pass an unconfigured port.
	return &ExportService{repository: repository, store: store, buffer: buffer, options: options}, nil
}

// Create validates an export and records its options/output binding. Content is read at execution.
func (s *ExportService) Create(ctx context.Context, actor biz.Actor, projectID int64, in ExportInput) (int64, error) {
	if s.store == nil {
		return 0, &biz.Error{Code: biz.CodeUnavailable, Message: exportStorageUnavailable}
	}
	normalized, err := normalizeExport(in)
	if err != nil {
		return 0, err
	}
	var taskID int64
	err = s.repository.WithinExport(ctx, actor.ID, func(w ExportWriter) error {
		snapshot, err := w.Freeze(ctx, projectID, normalized)
		if err != nil {
			return err
		}
		snapshot.CreatedAt = time.Now().UTC()
		extension := ".txt"
		if normalized.Format == "zip" {
			extension = ".zip"
		}
		output := NewObjectRef(s.options.OutputPrefix, extension)
		snapshot.Output = &output
		prepared, err := prepareSnapshot(snapshot, normalized.Format)
		if err != nil {
			return err
		}
		task, err := w.CreateExport(ctx, projectID, actor.ID, normalized, prepared)
		if err != nil {
			return err
		}
		if err = w.EnqueueExport(ctx, task.ID); err != nil {
			return err
		}
		taskID = task.ID
		return nil
	})
	return taskID, err
}

// Get reads task metadata and its output binding; generated content is not retained in the record.
func (s *ExportService) Get(ctx context.Context, id int64) (ExportRecord, error) {
	return s.repository.Export(ctx, id)
}

// Retry copies the operation and target to a new task. Execution reads current saved content;
// independent output paths ensure cleanup from A cannot remove B.
func (s *ExportService) Retry(ctx context.Context, actor biz.Actor, id int64) (ExportTask, error) {
	if s.store == nil {
		return ExportTask{}, &biz.Error{Code: biz.CodeUnavailable, Message: exportStorageUnavailable}
	}
	var value ExportTask
	err := s.repository.WithinExport(ctx, actor.ID, func(w ExportWriter) error {
		original, err := w.LockExport(ctx, id)
		if err != nil {
			return err
		}
		if err := original.Task.CheckRetry(actor); err != nil {
			return err
		}
		snapshot, err := w.Freeze(ctx, original.Task.ProjectID, ExportInput{ScopePageID: original.Task.ScopePageID, Mode: original.Task.Mode, Format: original.Task.Format})
		if err != nil {
			return err
		}
		extension := ".txt"
		if original.Task.Format == "zip" {
			extension = ".zip"
		}
		output := NewObjectRef(s.options.OutputPrefix, extension)
		snapshot.Output = &output
		value, err = w.RetryExport(ctx, original, actor.ID, snapshot)
		if err != nil {
			return err
		}
		return nil
	})
	return value, err
}

func (s *ExportService) List(ctx context.Context, query ExportListQuery) (biz.PageResult[ExportListItem], error) {
	if err := query.Page.Validate(); err != nil {
		return biz.PageResult[ExportListItem]{}, err
	}
	if query.ProjectID <= 0 {
		return biz.PageResult[ExportListItem]{}, &biz.Error{Code: biz.CodeInvalid, Message: "A valid export scope is required"}
	}
	return s.repository.ListExports(ctx, query)
}

// Cancel stops one task. Only its creator, or an administrator, may cancel it personally.
func (s *ExportService) Cancel(ctx context.Context, actor biz.Actor, id int64) (ExportTask, error) {
	ctx, cancel := exportReceiptContext(ctx)
	defer cancel()
	var value ExportTask
	err := s.repository.WithinExport(ctx, actor.ID, func(w ExportWriter) error {
		record, err := w.LockExport(ctx, id)
		if err != nil {
			return err
		}
		current := record.Task
		if err := current.CheckCancel(actor); err != nil {
			return err
		}
		location, err := s.outputLocation(record)
		if err != nil {
			return err
		}
		value, err = w.CancelExport(ctx, current)
		if err != nil {
			return err
		}
		return w.EnqueueExportCleanup(ctx, id, location)
	})
	if err != nil {
		return ExportTask{}, err
	}
	return value, nil
}

// Run executes one accepted task. The account and its permission were checked when the request was
// accepted; only the frozen snapshot, the originals it needs and the terminal state are re-checked.
func (s *ExportService) Run(ctx context.Context, id int64) error {
	if s.store == nil {
		return &biz.Error{Code: biz.CodeUnavailable, Message: exportStorageUnavailable}
	}
	return s.repository.WithinExportExecution(ctx, id, func(repository ExportRepository) error {
		scoped := &ExportService{repository: repository, store: s.store, buffer: s.buffer, options: s.options}
		return scoped.run(ctx, id)
	})
}

func (s *ExportService) run(ctx context.Context, id int64) error {
	record, claimed, err := s.repository.ClaimExport(ctx, id)
	if err != nil {
		return err
	}
	if !claimed {
		// A terminal or missing task is not an error: the job simply has nothing to do.
		return nil
	}
	task, snapshot := record.Task, record.Snapshot
	location, locationErr := s.outputLocation(record)
	fail := func(code string, cause error) error {
		receiptCtx, cancel := exportReceiptContext(ctx)
		defer cancel()
		// Commit can have succeeded even when the connection lost its response.
		current, readErr := s.repository.Export(receiptCtx, id)
		if readErr == nil && current.Task.Status == tasks.StatusSucceeded {
			return nil
		}
		if err := s.repository.FailExport(receiptCtx, id, code, location); err != nil {
			return errors.Join(cause, err)
		}
		return cause
	}
	if locationErr != nil {
		return fail("snapshot_invalid", locationErr)
	}
	// The in-memory snapshot was read when execution started; it is never stored in PG.
	snapshot, err = prepareSnapshot(snapshot, task.Format)
	if err != nil {
		return fail("input_invalid", err)
	}
	if err := checkOriginalAccess(ctx, s.repository, snapshot, task.Format); err != nil {
		return fail("image_unavailable", err)
	}
	file, err := s.buffer()
	if err != nil {
		return fail("build_failed", err)
	}
	defer func() { _ = file.Close() }()
	hash := sha256.New()
	contentType, err := s.build(ctx, snapshot, task.Format, io.MultiWriter(file, hash))
	if err != nil {
		return fail("build_failed", err)
	}
	size, err := file.Seek(0, io.SeekEnd)
	if err != nil {
		return fail("build_failed", err)
	}
	if _, err = file.Seek(0, io.SeekStart); err != nil {
		return fail("build_failed", err)
	}
	checksum := hex.EncodeToString(hash.Sum(nil))
	ext := ".txt"
	if task.Format == "zip" {
		ext = ".zip"
	}
	meta, probe := s.store.Stat(ctx, location)
	switch {
	case probe == nil:
		if meta.Checksum != checksum || meta.Size != size {
			return fail("object_conflict", &biz.Error{Code: biz.CodeConflict, Message: "Export object differs"})
		}
	case errors.Is(probe, ErrObjectMissing):
		_, err = s.store.Put(ctx, location, file, PutMetadata{Size: size, ContentType: contentType, Checksum: checksum})
		if err != nil {
			// A lost upload response is reconciled before deciding whether the task failed.
			probeCtx, cancel := exportReceiptContext(ctx)
			found, probeErr := s.store.Stat(probeCtx, location)
			cancel()
			if probeErr != nil || found.Size != size || found.Checksum != checksum {
				return fail("upload_failed", err)
			}
		}
	default:
		return fail("storage_failed", probe)
	}
	name := exportFileName(snapshot.Project, ext)
	artifact := Artifact{
		Name:        name,
		ContentType: contentType,
		Checksum:    checksum,
		Size:        size,
		Location:    location,
	}
	err = s.repository.WithinExport(ctx, task.InitiatedBy, func(w ExportWriter) error {
		if err := w.LockProject(ctx, task.ProjectID); err != nil {
			return err
		}
		current, err := w.LockExport(ctx, id)
		if err != nil {
			return err
		}
		// A cancelled or finished task is never overwritten by a late success.
		if current.Task.Status == tasks.StatusSucceeded {
			return nil
		}
		if current.Task.Status == tasks.StatusCancelled || current.Task.Status == tasks.StatusFailed {
			return w.EnqueueExportCleanup(ctx, id, location)
		}
		if err = checkOriginalAccess(ctx, w, snapshot, task.Format); err != nil {
			return err
		}
		_, err = w.CompleteExport(ctx, current.Task, artifact)
		return err
	})
	if err != nil {
		return fail("commit_failed", err)
	}
	return nil
}

func exportReceiptContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
}

func (s *ExportService) outputLocation(record ExportRecord) (ObjectRef, error) {
	if record.Snapshot.Output == nil || record.Snapshot.Output.Path == "" {
		return ObjectRef{}, &biz.Error{Code: biz.CodeConflict, Message: "导出任务缺少已冻结的文件路径，无法继续。请重新创建导出。"}
	}
	return *record.Snapshot.Output, nil
}

// Cleanup uses the same session lock as Run, so it cannot delete an object being published.
func (s *ExportService) Cleanup(ctx context.Context, id int64, location ObjectRef) error {
	if s.store == nil {
		return &biz.Error{Code: biz.CodeUnavailable, Message: exportStorageUnavailable}
	}
	return s.repository.WithinExportExecution(ctx, id, func(repository ExportRepository) error {
		record, err := repository.Export(ctx, id)
		var missing *biz.Error
		if err != nil && (!errors.As(err, &missing) || missing.Code != biz.CodeNotFound) {
			return err
		}
		if err == nil {
			if record.Task.Status == tasks.StatusQueued || record.Task.Status == tasks.StatusRunning {
				return nil
			}
			if record.Task.Status == tasks.StatusSucceeded {
				if record.Task.ArtifactAssetID == nil {
					return nil
				}
				artifact, err := repository.Asset(ctx, *record.Task.ArtifactAssetID)
				if err != nil {
					return err
				}
				if artifact.Status != "archived" {
					return nil
				}
				location = artifact.Location
			}
		}
		return s.store.Delete(ctx, location)
	})
}

// Build prepares an independent snapshot before writing it. Accepted tasks already hold this
// prepared plan, so the worker writes it directly without repeating static format validation.
func (s *ExportService) Build(ctx context.Context, snapshot Snapshot, format string, dst io.Writer) (string, error) {
	prepared, err := prepareSnapshot(snapshot, format)
	if err != nil {
		return "", err
	}
	return s.build(ctx, prepared, format, dst)
}

func (s *ExportService) build(ctx context.Context, snapshot Snapshot, format string, dst io.Writer) (string, error) {
	writer := &exportWriter{ctx: ctx, dst: dst}
	if format == "labelplus" {
		return "text/plain; charset=utf-8", WriteLabelplus(writer, snapshot)
	}
	archive := zip.NewWriter(writer)
	create := func(name string) (io.Writer, error) {
		writer, err := archive.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate})
		if err != nil {
			return nil, err
		}
		return &exportWriter{ctx: ctx, dst: writer}, nil
	}
	writeBytes := func(name string, body []byte) error {
		writer, err := create(name)
		if err != nil {
			return err
		}
		_, err = writer.Write(body)
		return err
	}
	// translations.txt keeps the entry name and bytes that the Photoshop Labelplus workflow expects.
	labelWriter, err := create("translations.txt")
	if err != nil {
		return "", err
	}
	if err = WriteLabelplus(labelWriter, snapshot); err != nil {
		return "", err
	}
	meta, err := projectJSON(snapshot, format)
	if err != nil {
		return "", err
	}
	if err = writeBytes("project.json", meta); err != nil {
		return "", err
	}
	for _, file := range snapshot.Pages {
		if err = ctx.Err(); err != nil {
			return "", err
		}
		if file.Kind == "text" {
			writer, err := create("translated/" + file.Path)
			if err != nil {
				return "", err
			}
			for _, src := range file.Sources {
				if _, err := io.WriteString(writer, src.Content); err != nil {
					return "", err
				}
			}
		}
		if file.ObjectRef == nil {
			continue
		}
		directory, _, _ := exportOriginalKind(file.Kind)
		writer, err := create(directory + "/" + file.Path)
		if err != nil {
			return "", err
		}
		body, err := s.store.Open(ctx, *file.ObjectRef)
		if err != nil {
			return "", err
		}
		err = addOriginal(ctx, writer, body)
		closeErr := body.Close()
		if err != nil {
			return "", err
		}
		if closeErr != nil {
			return "", closeErr
		}
	}
	// The missing-translation list is part of the artifact so the download is self-contained.
	if report := exportErrors(snapshot); len(report) > 0 {
		if err = writeBytes("errors.txt", report); err != nil {
			return "", err
		}
	}
	return "application/zip", archive.Close()
}

// checkOriginalAccess re-reads every original a ZIP needs through the given reader, which locks the
// asset row while the caller's transaction derives its result from it.
func checkOriginalAccess(ctx context.Context, reader AssetReader, snapshot Snapshot, format string) error {
	if format != "zip" {
		return nil
	}
	for _, file := range snapshot.Pages {
		_, purpose, label := exportOriginalKind(file.Kind)
		if purpose == "" || (file.Kind == "text" && file.AssetID == nil && file.ObjectRef == nil) {
			continue
		}
		if file.AssetID == nil {
			if file.Kind != "image" {
				return &biz.Error{Code: biz.CodeConflict, Reason: biz.ReasonExportOriginalUnavailable, Message: fmt.Sprintf("文件“%s”缺少%s记录，无法打包 zip。请重新上传此文件后创建导出。", exportPageLabel(file), label)}
			}
			return &biz.Error{Code: biz.CodeConflict, Reason: biz.ReasonExportOriginalUnavailable, Message: fmt.Sprintf("页面“%s”缺少原图记录，无法打包 zip。请核验原图或更换图片后重新创建导出，也可选择 txt（LabelPlus）仅导出译文。", exportPageLabel(file))}
		}
		if file.ObjectRef == nil {
			return &biz.Error{Code: biz.CodeConflict, Reason: biz.ReasonExportOriginalUnavailable, Message: missingExportOriginal(file)}
		}
		value, err := reader.Asset(ctx, *file.AssetID)
		if err != nil {
			message := fmt.Sprintf("页面“%s”的原图无法读取。请核验原图或更换图片后重新创建导出，也可选择 txt（LabelPlus）仅导出译文。", exportPageLabel(file))
			if file.Kind != "image" {
				message = fmt.Sprintf("文件“%s”的%s无法读取。请重新上传此文件后创建导出。", exportPageLabel(file), label)
			}
			var failure *biz.Error
			if errors.As(err, &failure) {
				return &biz.Error{Code: failure.Code, Reason: failure.Reason, Message: message, Cause: err}
			}
			return fmt.Errorf("%s：%w", message, err)
		}
		if value.Status != "ready" || value.AccessState != "open" || value.Purpose != purpose {
			message := fmt.Sprintf("文件“%s”的%s已失效或不可访问。请重新上传此文件后创建导出。", exportPageLabel(file), label)
			if file.Kind == "image" {
				message = fmt.Sprintf("页面“%s”的原图已失效或不可访问。请核验原图或更换图片后重新创建导出，也可选择 txt（LabelPlus）仅导出译文。", exportPageLabel(file))
			}
			return &biz.Error{Code: biz.CodeConflict, Reason: biz.ReasonExportOriginalUnavailable, Message: message}
		}
	}
	return nil
}

// prepareSnapshot creates safe, unique output names and validates only facts the format consumes.
// Renaming an export entry never changes its stored filename or physical storage path.
func prepareSnapshot(snapshot Snapshot, format string) (Snapshot, error) {
	if snapshot.Warnings == nil {
		snapshot.Warnings = []Warning{}
	}
	snapshot.Pages = append([]ExportPage{}, snapshot.Pages...)
	reserved := map[string]bool{}
	for i := range snapshot.Pages {
		file := &snapshot.Pages[i]
		if format == "labelplus" && file.Kind != "image" {
			continue
		}
		file.Path = exportPath(file.Path)
		reserved[file.Path] = true
	}
	used := map[string]bool{}
	for i := range snapshot.Pages {
		file := &snapshot.Pages[i]
		if format == "labelplus" && file.Kind != "image" {
			continue
		}
		if used[file.Path] {
			ext := path.Ext(file.Path)
			stem := strings.TrimSuffix(file.Path, ext)
			for suffix := 2; ; suffix++ {
				candidate := fmt.Sprintf("%s (%d)%s", stem, suffix, ext)
				if !reserved[candidate] && !used[candidate] {
					file.Path = candidate
					break
				}
			}
		}
		used[file.Path] = true
		if format == "zip" && file.ObjectRef == nil && (file.Kind == "image" || file.AssetID != nil) {
			return Snapshot{}, &biz.Error{Code: biz.CodeConflict, Reason: biz.ReasonExportOriginalUnavailable, Message: missingExportOriginal(*file)}
		}
		for sourceIndex, source := range file.Sources {
			if source.Content == "" && source.Requirement == "required" {
				snapshot.Warnings = append(snapshot.Warnings, Warning{SourceID: source.SourceID, Kind: "missing_translation"})
			}
			if file.Kind == "image" && source.Content != "" && (source.X == nil || source.Y == nil || source.PositionType == nil) {
				order := exportSourceOrder(source, sourceIndex)
				missing := []string{}
				if source.X == nil || source.Y == nil {
					missing = append(missing, "标记坐标")
				}
				if source.PositionType == nil {
					missing = append(missing, "框内/框外类型")
				}
				return Snapshot{}, &biz.Error{Code: biz.CodeConflict, Reason: biz.ReasonExportMarkerRequired, Message: fmt.Sprintf("页面“%s”的第 %d 个条目缺少%s，无法导出。请回到翻译工作台补齐并点击“保存修改”；本地未保存的修改不会参与导出。", exportPageLabel(*file), order, strings.Join(missing, "及"))}
			}
		}
	}
	return snapshot, nil
}

func exportSourceOrder(source ExportSource, index int) int {
	if source.DisplayOrder > 0 {
		return source.DisplayOrder
	}
	return index + 1
}

// exportPath retains the directory structure using safe filename segments. Stored names are
// untouched; empty, absolute and traversal segments never become archive entry paths.
func exportPath(value string) string {
	parts := strings.Split(strings.ReplaceAll(value, "\\", "/"), "/")
	clean := make([]string, 0, len(parts))
	for _, part := range parts {
		name := safeFileName(part)
		if name == "" || name == "." || name == ".." {
			continue
		}
		clean = append(clean, name)
	}
	if len(clean) == 0 {
		return "page"
	}
	return strings.Join(clean, "/")
}

func exportPageLabel(file ExportPage) string {
	if strings.TrimSpace(file.DisplayName) != "" {
		return file.DisplayName
	}
	return biz.FileDisplayName(path.Base(file.Path))
}

func exportOriginalKind(kind string) (directory, purpose, label string) {
	switch kind {
	case "image":
		return "images", "source_image", "原图"
	case "text":
		return "originals", "source_text", "原始文本"
	}
	return "", "", ""
}

func missingExportOriginal(file ExportPage) string {
	if file.Kind == "image" {
		return fmt.Sprintf("页面“%s”缺少原图存储位置，无法打包 zip。请核验原图或更换图片后重试，也可选择 txt（LabelPlus）仅导出译文。", exportPageLabel(file))
	}
	_, _, label := exportOriginalKind(file.Kind)
	return fmt.Sprintf("文件“%s”缺少%s存储位置，无法打包 zip。请重新上传此文件后创建导出。", exportPageLabel(file), label)
}

// normalizeExport applies the documented defaults and refuses unknown modes and formats.
func normalizeExport(in ExportInput) (ExportInput, error) {
	if in.Mode == "" {
		in.Mode = "draft"
	}
	if in.Format == "" {
		in.Format = "labelplus"
	}
	if in.Mode != "draft" && in.Mode != "proofread_only" {
		return ExportInput{}, &biz.Error{Code: biz.CodeInvalid, Message: "译文来源无效，请选择“已保存”或“已校对”。"}
	}
	if in.Format != "labelplus" && in.Format != "zip" {
		return ExportInput{}, &biz.Error{Code: biz.CodeInvalid, Message: "导出格式无效，请选择 zip 或 txt（LabelPlus）。"}
	}
	return in, nil
}

func windowsLines(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n"), "\n", "\r\n")
}

// WriteLabelplus writes the prepared image entries the Photoshop workflow imports.
func WriteLabelplus(out io.Writer, snapshot Snapshot) error {
	if _, err := io.WriteString(out, "1,0\r\n-\r\n框内\r\n框外\r\n-\r\n可使用 LabelPlus Photoshop 脚本导入 psd 中\r\n"); err != nil {
		return err
	}
	for _, file := range snapshot.Pages {
		if file.Kind != "image" {
			continue
		}
		if _, err := fmt.Fprintf(out, ">>>>>>>>[%s]<<<<<<<<\r\n", file.Path); err != nil {
			return err
		}
		for i, source := range file.Sources {
			// moeflow writes marked empty entries too. An unmarked empty entry has no
			// LabelPlus representation and must not prevent the other entries exporting.
			if source.Content == "" && (source.X == nil || source.Y == nil || source.PositionType == nil) {
				continue
			}
			group := 1
			if *source.PositionType == "outside" {
				group = 2
			}
			if _, err := fmt.Fprintf(out, "----------------[%d]----------------[%s,%s,%d]\r\n%s\r\n", exportSourceOrder(source, i), labelplusCoordinate(*source.X), labelplusCoordinate(*source.Y), group, windowsLines(source.Content)); err != nil {
				return err
			}
		}
	}
	return nil
}

func labelplusCoordinate(value float64) string {
	result := strconv.FormatFloat(value, 'g', -1, 64)
	if !strings.ContainsAny(result, ".e") {
		result += ".0"
	}
	return result
}

type exportWriter struct {
	ctx context.Context
	dst io.Writer
}

func (w *exportWriter) Write(value []byte) (int, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	return w.dst.Write(value)
}

// addOriginal streams an original while respecting task cancellation.
func addOriginal(ctx context.Context, writer io.Writer, body io.Reader) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	_, err := io.Copy(writer, exportReader{ctx: ctx, body: body})
	return err
}

type exportReader struct {
	ctx  context.Context
	body io.Reader
}

func (r exportReader) Read(buffer []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.body.Read(buffer)
}

// projectJSON reports the frozen project and target metadata for the artifact.
func projectJSON(s Snapshot, format string) ([]byte, error) {
	images, required, translated := 0, 0, 0
	for _, file := range s.Pages {
		if file.Kind == "image" {
			images++
		}
		for _, src := range file.Sources {
			if src.Requirement != "required" {
				continue
			}
			required++
			if src.Content != "" {
				translated++
			}
		}
	}
	languages := []string{}
	if s.Project.TargetLanguage != "" {
		languages = append(languages, s.Project.TargetLanguage)
	}
	return json.MarshalIndent(map[string]any{
		"name":             s.Project.Name,
		"intro":            s.Project.Description,
		"source_language":  s.Project.SourceLanguage,
		"collection_label": s.Project.CollectionLabel,
		"status":           s.Project.Status,
		"create_time":      s.CreatedAt.UTC().Format(time.RFC3339),
		"target_languages": languages,
		"output_id":        strconv.FormatInt(s.ID, 10),
		"output_language":  s.Project.TargetLanguage,
		"output_format":    format,
		"output_mode":      s.Mode,
		"snapshot_version": s.Version,
		"image_count":      images,
		"required_count":   required,
		"translated_count": translated,
	}, "", "  ")
}

// exportErrors lists the frozen missing-translation warnings; empty means the export is complete.
func exportErrors(s Snapshot) []byte {
	if len(s.Warnings) == 0 {
		return nil
	}
	paths := map[int64]string{}
	for _, file := range s.Pages {
		for _, src := range file.Sources {
			paths[src.SourceID] = file.Path
		}
	}
	var out bytes.Buffer
	fmt.Fprintf(&out, "Project Name: %s\r\nProject ID:   %d\r\nOutput ID:    %d\r\n",
		s.Project.Name, s.Project.ID, s.ID)
	out.WriteString("------------------------\r\n")
	for _, w := range s.Warnings {
		if p := paths[w.SourceID]; p != "" {
			fmt.Fprintf(&out, "%s <%d> %s\r\n", p, w.SourceID, w.Kind)
			continue
		}
		fmt.Fprintf(&out, "<%d> %s\r\n", w.SourceID, w.Kind)
	}
	return out.Bytes()
}

// exportFileName mirrors the legacy download name so users can tell exports apart.
func exportFileName(project SnapshotProject, ext string) string {
	parts := []string{}
	for _, part := range []string{project.CollectionLabel, project.Name, project.TargetLanguage} {
		if strings.TrimSpace(part) != "" {
			parts = append(parts, part)
		}
	}
	name := safeFileName(strings.Join(parts, " - "))
	if name == "" {
		name = tasks.KindExport
	}
	return name + ext
}

// safeFileName replaces characters that are unsafe in a filename or Content-Disposition header.
func safeFileName(value string) string {
	var b strings.Builder
	for _, r := range value {
		if r < 0x20 || r == 0x7f || strings.ContainsRune(`/\?%*:|"<>`, r) {
			b.WriteRune('_')
			continue
		}
		b.WriteRune(r)
	}
	out := strings.Join(strings.Fields(b.String()), " ")
	if utf8.RuneCountInString(out) > 120 {
		out = strings.TrimSpace(string([]rune(out)[:120]))
	}
	return out
}

// SettleFailure uses a fresh execution connection after queue recovery is exhausted.
// State and cleanup scheduling commit together; finished receipts keep their state.
func (s *ExportService) SettleFailure(ctx context.Context, id int64) error {
	return s.repository.WithinExportExecution(ctx, id, func(repository ExportRepository) error {
		record, err := repository.Export(ctx, id)
		var failure *biz.Error
		if errors.As(err, &failure) && failure.Code == biz.CodeNotFound {
			return nil
		}
		if err != nil {
			return err
		}
		if record.Task.Status == tasks.StatusSucceeded {
			return nil
		}
		location := ObjectRef{}
		if record.Snapshot.Output != nil {
			location = *record.Snapshot.Output
		}
		return repository.FailExport(ctx, id, "delivery_exhausted", location)
	})
}
