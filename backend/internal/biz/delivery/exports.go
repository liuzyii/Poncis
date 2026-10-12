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
	"os"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"poncis/backend/internal/biz"
)

type ExportTask struct {
	ID              int64
	ProjectID       int64
	TargetID        int64
	ScopeFileID     *int64
	Mode            string
	Format          string
	Status          string
	ArtifactAssetID *int64
	CreatedBy       int64
	Error           *string
	RequestKey      string
	CreatedAt       time.Time
}
type ExportInput struct {
	ScopeFileID *int64 `json:"scope_file_id,omitempty,string"`
	Mode        string `json:"mode"`
	Format      string `json:"format"`
}
type Warning struct {
	SourceID int64  `json:"source_id,string"`
	Kind     string `json:"kind"`
}
type ExportSource struct {
	DisplayOrder   int      `json:"display_order,omitempty"`
	Requirement    string   `json:"requirement"`
	SourceID       int64    `json:"source_id,string"`
	Content        string   `json:"content"`
	X              *float64 `json:"x"`
	Y              *float64 `json:"y"`
	PositionType   *string  `json:"position_type"`
	LineBreakAfter *bool    `json:"line_break_after"`
}
type ExportFile struct {
	FileID      int64          `json:"file_id,string"`
	DisplayName string         `json:"display_name,omitempty"`
	Path        string         `json:"path"`
	Kind        string         `json:"kind"`
	AssetID     *int64         `json:"asset_id,string"`
	ObjectRef   *ObjectRef     `json:"object_ref,omitempty"`
	Sources     []ExportSource `json:"sources"`
}
type SnapshotProject struct {
	ID                int64    `json:"id,string"`
	Name              string   `json:"name"`
	Description       string   `json:"description"`
	SourceLanguage    string   `json:"source_language"`
	SourceTitle       string   `json:"source_title"`
	TargetTitle       string   `json:"target_title"`
	CollectionLabel   string   `json:"collection_label"`
	Tags              []string `json:"tags"`
	Status            string   `json:"status"`
	TargetID          int64    `json:"target_id,string"`
	TargetLanguage    string   `json:"target_language"`
	TargetDescription string   `json:"target_description"`
}
type Snapshot struct {
	ID        int64           `json:"id,string"`
	Version   int             `json:"version"`
	Project   SnapshotProject `json:"project"`
	Mode      string          `json:"mode"`
	CreatedAt time.Time       `json:"created_at"`
	Files     []ExportFile    `json:"files"`
	Warnings  []Warning       `json:"warnings"`
	// Output persists the accepted task's destination, independently of later runtime configuration.
	Output *ObjectRef `json:"output,omitempty"`
}
type ExportRecord struct {
	Task     ExportTask
	Snapshot Snapshot
}
type Artifact struct {
	Name        string
	DisplayName string
	ContentType string
	Checksum    string
	Size        int64
	Location    ObjectRef
}
type ExportWriter interface {
	AssetReader
	Operation(context.Context, int64, int64, string, ExportInput, func() (int64, error)) (int64, error)
	Freeze(context.Context, int64, ExportInput) (Snapshot, error)
	CreateExport(context.Context, int64, int64, string, ExportInput, Snapshot) (ExportTask, error)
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
	options    AssetOptions
}

const exportStorageUnavailable = "导出存储服务尚未配置，请联系管理员检查存储配置后重试。"

// ExportStore exposes packaging originals, publishing an artifact and removing its physical object.
type ExportStore interface {
	Open(context.Context, ObjectRef) (io.ReadCloser, error)
	Stat(context.Context, ObjectRef) (ObjectMetadata, error)
	Put(context.Context, ObjectRef, io.Reader, PutMetadata) (ObjectMetadata, error)
	Delete(context.Context, ObjectRef) error
}

func NewExportService(repository ExportRepository, store ExportStore, options AssetOptions) (*ExportService, error) {
	if repository == nil {
		return nil, errors.New("export service requires a repository")
	}
	// A missing store is answered per call as unavailable, so assembly can pass an unconfigured port.
	return &ExportService{repository: repository, store: store, options: options}, nil
}

// Create accepts one export request and answers with the task identifier. Freezing, the task row and
// the queue job all belong to one transaction, and the request is idempotent per key.
func (s *ExportService) Create(ctx context.Context, actor biz.Actor, projectID int64, key string, in ExportInput) (int64, error) {
	if s.store == nil {
		return 0, &biz.Error{Code: biz.CodeUnavailable, Message: exportStorageUnavailable}
	}
	normalized, err := normalizeExport(in)
	if err != nil {
		return 0, err
	}
	var taskID int64
	err = s.repository.WithinExport(ctx, actor.ID, func(w ExportWriter) error {
		result, err := w.Operation(ctx, projectID, actor.ID, key, normalized, func() (int64, error) {
			snapshot, err := w.Freeze(ctx, projectID, normalized)
			if err != nil {
				return 0, err
			}
			snapshot.CreatedAt = time.Now().UTC()
			output := s.options.Location
			output.Key = s.options.OutputPrefix
			output.VersionID = nil
			snapshot.Output = &output
			prepared, err := prepareSnapshot(snapshot, normalized.Format)
			if err != nil {
				return 0, err
			}
			task, err := w.CreateExport(ctx, projectID, actor.ID, key, normalized, prepared)
			if err != nil {
				return 0, err
			}
			if err = w.EnqueueExport(ctx, task.ID); err != nil {
				return 0, err
			}
			return task.ID, nil
		})
		if err != nil {
			return err
		}
		taskID = result
		return nil
	})
	if err != nil {
		return 0, err
	}
	return taskID, nil
}

// Get reads one task with its frozen snapshot.
func (s *ExportService) Get(ctx context.Context, id int64) (ExportRecord, error) {
	return s.repository.Export(ctx, id)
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

// Remove retains the completed task's history while retiring its downloadable artifact.
func (s *ExportService) Remove(ctx context.Context, actor biz.Actor, id int64) error {
	record, err := s.repository.Export(ctx, id)
	if err != nil {
		return err
	}
	return s.repository.WithinExport(ctx, actor.ID, func(w ExportWriter) error {
		if err := w.LockProject(ctx, record.Task.ProjectID); err != nil {
			return err
		}
		current, err := w.LockExport(ctx, id)
		if err != nil {
			return err
		}
		if current.Task.CreatedBy != actor.ID && !actor.Admin {
			return &biz.Error{Code: biz.CodeForbidden, Message: "Permission denied"}
		}
		if current.Task.Status != "succeeded" {
			return &biz.Error{Code: biz.CodeConflict, Message: "Export is not completed"}
		}
		return w.RemoveExportArtifact(ctx, current.Task)
	})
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
		if current.CreatedBy != actor.ID && !actor.Admin {
			return &biz.Error{Code: biz.CodeForbidden, Message: "Permission denied"}
		}
		if current.Status == "cancelled" {
			value = current
			return nil
		}
		if current.Status != "queued" && current.Status != "running" {
			return &biz.Error{Code: biz.CodeConflict, Message: "Export is already finished"}
		}
		value, err = w.CancelExport(ctx, current)
		if err != nil {
			return err
		}
		return w.EnqueueExportCleanup(ctx, id, s.outputLocation(record))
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
		scoped := &ExportService{repository: repository, store: s.store, options: s.options}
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
	location := s.outputLocation(record)
	fail := func(code string, cause error) error {
		receiptCtx, cancel := exportReceiptContext(ctx)
		defer cancel()
		// Commit can have succeeded even when the connection lost its response.
		current, readErr := s.repository.Export(receiptCtx, id)
		if readErr == nil && current.Task.Status == "succeeded" {
			return nil
		}
		if err := s.repository.FailExport(receiptCtx, id, code, location); err != nil {
			return errors.Join(cause, err)
		}
		return cause
	}
	// A snapshot freezes content and versions, but never freezes permission to read an original.
	if err := checkOriginalAccess(ctx, s.repository, snapshot, task.Format); err != nil {
		return fail("image_unavailable", err)
	}
	file, err := os.CreateTemp("", "poncis-export-*")
	if err != nil {
		return fail("build_failed", err)
	}
	defer func() { _ = file.Close(); _ = os.Remove(file.Name()) }()
	hash := sha256.New()
	contentType, err := s.Build(ctx, snapshot, task.Format, io.MultiWriter(file, hash))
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
		meta, err = s.store.Put(ctx, location, file, PutMetadata{Size: size, ContentType: contentType, Checksum: checksum, RequireUnversioned: true})
		if err != nil {
			// A lost upload response is reconciled before deciding whether the task failed.
			probeCtx, cancel := exportReceiptContext(ctx)
			found, probeErr := s.store.Stat(probeCtx, location)
			cancel()
			if probeErr != nil || found.Size != size || found.Checksum != checksum {
				return fail("upload_failed", err)
			}
			meta = found
		}
	default:
		return fail("storage_failed", probe)
	}
	location.VersionID = meta.VersionID
	name := exportFileName(snapshot.Project, ext)
	artifact := Artifact{
		Name:        name,
		DisplayName: biz.FileDisplayName(name, "attachment"),
		ContentType: contentType,
		Checksum:    checksum,
		Size:        size,
		Location:    location,
	}
	err = s.repository.WithinExport(ctx, task.CreatedBy, func(w ExportWriter) error {
		if err := w.LockProject(ctx, task.ProjectID); err != nil {
			return err
		}
		current, err := w.LockExport(ctx, id)
		if err != nil {
			return err
		}
		// A cancelled or finished task is never overwritten by a late success.
		if current.Task.Status == "succeeded" {
			return nil
		}
		if current.Task.Status == "cancelled" || current.Task.Status == "failed" {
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

func (s *ExportService) outputLocation(record ExportRecord) ObjectRef {
	if record.Snapshot.Output != nil {
		return *record.Snapshot.Output
	}
	ext := ".txt"
	if record.Task.Format == "zip" {
		ext = ".zip"
	}
	location := s.options.Location
	location.Key = s.options.OutputPrefix + strconv.FormatInt(record.Task.ID, 10) + ext
	location.VersionID = nil
	return location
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
			if record.Task.Status == "queued" || record.Task.Status == "running" {
				return nil
			}
			if record.Task.Status == "succeeded" {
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
		meta, err := s.store.Stat(ctx, location)
		if errors.Is(err, ErrObjectMissing) {
			return nil
		}
		if err != nil {
			return err
		}
		location.VersionID = meta.VersionID
		return s.store.Delete(ctx, location)
	})
}

// Build writes the artifact and reports its content type. The whole output is bounded, and every
// archive entry name is checked before it is written.
func (s *ExportService) Build(ctx context.Context, snapshot Snapshot, format string, dst io.Writer) (string, error) {
	return s.build(ctx, snapshot, format, dst, maxExportBytes)
}

func (s *ExportService) build(ctx context.Context, snapshot Snapshot, format string, dst io.Writer, budget int64) (string, error) {
	compressed, content := budget, budget
	limited := &boundedWriter{ctx: ctx, dst: dst, remaining: &compressed, message: "Export exceeds 256 MiB"}
	if format == "labelplus" {
		return "text/plain; charset=utf-8", WriteLabelplus(limited, snapshot)
	}
	archive := zip.NewWriter(limited)
	create := func(name string) (io.Writer, error) {
		if !safePath(name) {
			return nil, &biz.Error{Code: biz.CodeInvalid, Message: "Unsafe ZIP path"}
		}
		writer, err := archive.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate})
		if err != nil {
			return nil, err
		}
		return &boundedWriter{ctx: ctx, dst: writer, remaining: &content, message: "ZIP content exceeds size limit"}, nil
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
	for _, file := range snapshot.Files {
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
				if src.LineBreakAfter != nil && *src.LineBreakAfter {
					if _, err := io.WriteString(writer, "\n"); err != nil {
						return "", err
					}
				}
			}
			continue
		}
		if file.ObjectRef == nil {
			continue
		}
		writer, err := create("images/" + file.Path)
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
	for _, file := range snapshot.Files {
		if file.Kind != "image" {
			continue
		}
		if file.AssetID == nil {
			return &biz.Error{Code: biz.CodeConflict, Message: fmt.Sprintf("页面“%s”缺少原图记录，无法打包 zip。请核验原图或更换图片后重新创建导出，也可选择 txt（LabelPlus）仅导出译文。", exportPageLabel(file))}
		}
		if file.ObjectRef == nil {
			return &biz.Error{Code: biz.CodeConflict, Message: missingExportImage(file)}
		}
		value, err := reader.Asset(ctx, *file.AssetID)
		if err != nil {
			message := fmt.Sprintf("页面“%s”的原图无法读取。请核验原图或更换图片后重新创建导出，也可选择 txt（LabelPlus）仅导出译文。", exportPageLabel(file))
			var failure *biz.Error
			if errors.As(err, &failure) {
				return &biz.Error{Code: failure.Code, Reason: failure.Reason, Message: message, Cause: err}
			}
			return fmt.Errorf("%s：%w", message, err)
		}
		if err := availableImage(value); err != nil {
			return &biz.Error{Code: biz.CodeConflict, Message: fmt.Sprintf("页面“%s”的原图已失效或不可访问。请核验原图或更换图片后重新创建导出，也可选择 txt（LabelPlus）仅导出译文。", exportPageLabel(file)), Cause: err}
		}
	}
	return nil
}

// prepareSnapshot applies the export rules to the frozen snapshot: safe and unique paths, marker
// completeness, the missing-translation list, and the originals a ZIP cannot do without.
func prepareSnapshot(snapshot Snapshot, format string) (Snapshot, error) {
	if snapshot.Warnings == nil {
		snapshot.Warnings = []Warning{}
	}
	if snapshot.Files == nil {
		snapshot.Files = []ExportFile{}
	}
	paths := map[string]string{}
	for i := range snapshot.Files {
		file := &snapshot.Files[i]
		if !safePath(file.Path) {
			return Snapshot{}, &biz.Error{Code: biz.CodeInvalid, Message: fmt.Sprintf("页面“%s”的实际文件名“%s”包含不支持的路径字符或目录片段，无法导出。请在文件设置中更换为文件名不含该路径内容的原稿；修改显示名不会改变实际文件名。", exportPageLabel(*file), file.Path)}
		}
		if previous, duplicate := paths[file.Path]; duplicate {
			return Snapshot{}, &biz.Error{Code: biz.CodeInvalid, Message: fmt.Sprintf("页面“%s”与页面“%s”的实际文件名“%s”重复，无法导出。请在文件设置中更换为不同文件名的原稿（条目会保留），或移除重复页面；修改显示名不会改变实际文件名。", exportPageLabel(*file), previous, file.Path)}
		}
		paths[file.Path] = exportPageLabel(*file)
		if format == "zip" && file.Kind == "image" && file.ObjectRef == nil {
			return Snapshot{}, &biz.Error{Code: biz.CodeConflict, Message: missingExportImage(*file)}
		}
		for sourceIndex, source := range file.Sources {
			if source.Content == "" && source.Requirement == "required" {
				snapshot.Warnings = append(snapshot.Warnings, Warning{SourceID: source.SourceID, Kind: "missing_translation"})
			}
			if file.Kind == "image" && (source.X == nil || source.Y == nil || source.PositionType == nil) {
				order := source.DisplayOrder
				if order < 1 {
					order = sourceIndex + 1
				}
				missing := []string{}
				if source.X == nil || source.Y == nil {
					missing = append(missing, "标记坐标")
				}
				if source.PositionType == nil {
					missing = append(missing, "框内/框外类型")
				}
				return Snapshot{}, &biz.Error{Code: biz.CodeConflict, Message: fmt.Sprintf("页面“%s”的第 %d 个条目缺少%s，无法导出。请回到翻译工作台补齐并点击“保存修改”；本地未保存的修改不会参与导出。", exportPageLabel(*file), order, strings.Join(missing, "及"))}
			}
		}
	}
	return snapshot, nil
}

func exportPageLabel(file ExportFile) string {
	if strings.TrimSpace(file.DisplayName) != "" {
		return file.DisplayName
	}
	return biz.FileDisplayName(path.Base(file.Path), file.Kind)
}

func missingExportImage(file ExportFile) string {
	return fmt.Sprintf("页面“%s”缺少原图存储位置，无法打包 zip。请核验原图或更换图片后重试，也可选择 txt（LabelPlus）仅导出译文。", exportPageLabel(file))
}

// normalizeExport applies the documented defaults and refuses unknown modes and formats.
func normalizeExport(in ExportInput) (ExportInput, error) {
	if in.Mode == "" {
		in.Mode = "draft"
	}
	if in.Format == "" {
		in.Format = "labelplus"
	}
	if in.Mode != "draft" && in.Mode != "selected_only" {
		return ExportInput{}, &biz.Error{Code: biz.CodeInvalid, Message: "译文来源无效，请选择“已保存”或“已校对”。"}
	}
	if in.Format != "labelplus" && in.Format != "zip" {
		return ExportInput{}, &biz.Error{Code: biz.CodeInvalid, Message: "导出格式无效，请选择 zip 或 txt（LabelPlus）。"}
	}
	return in, nil
}

// safePath accepts only a clean relative archive path.
func safePath(p string) bool {
	if p == "" || path.IsAbs(p) || strings.ContainsAny(p, "\\\x00\r\n") {
		return false
	}
	for _, part := range strings.Split(p, "/") {
		if part == "" || part == "." || part == ".." {
			return false
		}
	}
	return true
}

func windowsLines(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n"), "\n", "\r\n")
}

// WriteLabelplus writes the LabelPlus text the Photoshop workflow imports.
func WriteLabelplus(out io.Writer, snapshot Snapshot) error {
	if _, err := io.WriteString(out, "1,0\r\n-\r\n框内\r\n框外\r\n-\r\n可使用 LabelPlus Photoshop 脚本导入 psd 中\r\n"); err != nil {
		return err
	}
	for _, file := range snapshot.Files {
		if file.Kind != "image" {
			continue
		}
		if _, err := fmt.Fprintf(out, ">>>>>>>>[%s]<<<<<<<<\r\n", file.Path); err != nil {
			return err
		}
		for i, source := range file.Sources {
			if source.X == nil || source.Y == nil || source.PositionType == nil {
				return &biz.Error{Code: biz.CodeInvalid, Message: "Image source missing marker"}
			}
			group := 1
			if *source.PositionType == "outside" {
				group = 2
			}
			if _, err := fmt.Fprintf(out, "----------------[%d]----------------[%s,%s,%d]\r\n%s\r\n", i+1, strconv.FormatFloat(*source.X, 'f', -1, 64), strconv.FormatFloat(*source.Y, 'f', -1, 64), group, windowsLines(source.Content)); err != nil {
				return err
			}
		}
	}
	return nil
}

type boundedWriter struct {
	ctx       context.Context
	dst       io.Writer
	remaining *int64
	message   string
}

// Write refuses anything that would push the artifact past its total size limit.
func (w *boundedWriter) Write(value []byte) (int, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	if int64(len(value)) > *w.remaining {
		return 0, &biz.Error{Code: biz.CodeInvalid, Message: w.message}
	}
	n, err := w.dst.Write(value)
	*w.remaining -= int64(n)
	return n, err
}

const maxExportBytes = 256 * 1024 * 1024
const maxZIPSourceBytes = 32 * 1024 * 1024

// addOriginal copies one original into the archive, bounded both by the per-image limit and by the
// entry writer's shared content budget.
func addOriginal(ctx context.Context, writer io.Writer, body io.Reader) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	n, err := io.Copy(writer, io.LimitReader(exportReader{ctx: ctx, body: body}, maxZIPSourceBytes+1))
	if err != nil {
		return err
	}
	if n > maxZIPSourceBytes {
		return &biz.Error{Code: biz.CodeInvalid, Message: "ZIP source exceeds size limit"}
	}
	return nil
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
	for _, file := range s.Files {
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
	tags := s.Project.Tags
	if tags == nil {
		tags = []string{}
	}
	return json.MarshalIndent(map[string]any{
		"name":             s.Project.Name,
		"intro":            s.Project.Description,
		"source_language":  s.Project.SourceLanguage,
		"source_title":     s.Project.SourceTitle,
		"target_title":     s.Project.TargetTitle,
		"collection_label": s.Project.CollectionLabel,
		"tags":             tags,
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
	for _, file := range s.Files {
		for _, src := range file.Sources {
			paths[src.SourceID] = file.Path
		}
	}
	var out bytes.Buffer
	fmt.Fprintf(&out, "Project Name: %s\r\nProject ID:   %d\r\nTarget ID:    %d\r\nOutput ID:    %d\r\n",
		s.Project.Name, s.Project.ID, s.Project.TargetID, s.ID)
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
		name = "export"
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
