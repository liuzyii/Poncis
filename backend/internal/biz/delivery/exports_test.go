package delivery

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"poncis/backend/internal/biz"
)

type exportReceiptFixture struct {
	ExportRepository
	ExportWriter
	record          ExportRecord
	closed          bool
	failureContexts []context.Context
	cleanupCount    int
}

var errExportConnectionClosed = errors.New("synthetic connection closed")

func (r *exportReceiptFixture) Asset(context.Context, int64) (Asset, error) { return Asset{}, nil }
func (r *exportReceiptFixture) WithinExportExecution(ctx context.Context, _ int64, run func(ExportRepository) error) error {
	return run(r)
}
func (r *exportReceiptFixture) Export(ctx context.Context, _ int64) (ExportRecord, error) {
	if r.closed {
		return ExportRecord{}, errExportConnectionClosed
	}
	if err := ctx.Err(); err != nil {
		return ExportRecord{}, err
	}
	return r.record, nil
}
func (r *exportReceiptFixture) ClaimExport(ctx context.Context, _ int64) (ExportRecord, bool, error) {
	if err := ctx.Err(); err != nil {
		return ExportRecord{}, false, err
	}
	if r.record.Task.Status != "queued" && r.record.Task.Status != "running" {
		return r.record, false, nil
	}
	r.record.Task.Status = "running"
	return r.record, true, nil
}
func (r *exportReceiptFixture) WithinExport(ctx context.Context, _ int64, run func(ExportWriter) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if r.closed {
		return errExportConnectionClosed
	}
	return run(r)
}
func (r *exportReceiptFixture) LockProject(context.Context, int64) error { return nil }
func (r *exportReceiptFixture) LockExport(context.Context, int64) (ExportRecord, error) {
	return r.record, nil
}
func (r *exportReceiptFixture) CompleteExport(_ context.Context, _ ExportTask, _ Artifact) (ExportTask, error) {
	r.record.Task.Status = "succeeded"
	r.record.Task.ArtifactAssetID = new(int64(13))
	return r.record.Task, nil
}
func (r *exportReceiptFixture) FailExport(ctx context.Context, _ int64, code string, location ObjectRef) error {
	r.failureContexts = append(r.failureContexts, ctx)
	if r.closed {
		return errExportConnectionClosed
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if r.record.Task.Status != "succeeded" && r.record.Task.Status != "cancelled" {
		r.record.Task.Status = "failed"
		r.record.Task.Error = &code
	}
	if location.Path != "" {
		r.cleanupCount++
	}
	return nil
}
func (r *exportReceiptFixture) EnqueueExportCleanup(context.Context, int64, ObjectRef) error {
	r.cleanupCount++
	return nil
}

type exportReceiptStore struct {
	ObjectStore
	meta      ObjectMetadata
	exists    bool
	puts      int
	refs      []ObjectRef
	statError func() error
	afterPut  func() error
}

func (s *exportReceiptStore) Stat(_ context.Context, ref ObjectRef) (ObjectMetadata, error) {
	s.refs = append(s.refs, ref)
	if s.statError != nil {
		return ObjectMetadata{}, s.statError()
	}
	if !s.exists {
		return ObjectMetadata{}, ErrObjectMissing
	}
	return s.meta, nil
}
func (s *exportReceiptStore) Put(_ context.Context, ref ObjectRef, _ io.Reader, metadata PutMetadata) (ObjectMetadata, error) {
	s.refs = append(s.refs, ref)
	s.puts++
	s.exists = true
	s.meta = ObjectMetadata{Size: metadata.Size, ContentType: metadata.ContentType, Checksum: metadata.Checksum}
	if s.afterPut != nil {
		return ObjectMetadata{}, s.afterPut()
	}
	return s.meta, nil
}

func exportReceiptTestFixture() *exportReceiptFixture {
	output := ObjectRef{Path: "outputs/12.txt"}
	return &exportReceiptFixture{record: ExportRecord{Task: ExportTask{ID: 12, ProjectID: 10, CreatedBy: 11, Format: "labelplus", Status: "queued"}, Snapshot: Snapshot{Output: &output}}}
}

func TestSnapshotStoresOnlyProviderNeutralPaths(t *testing.T) {
	snapshot := Snapshot{
		Files:  []ExportFile{{Path: "page.jpg", ObjectRef: &ObjectRef{Path: "files/7.jpg"}}},
		Output: &ObjectRef{Path: "outputs/12.zip"},
	}
	body, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	var stored struct {
		Files []struct {
			ObjectRef map[string]string `json:"object_ref"`
		} `json:"files"`
		Output map[string]string `json:"output"`
	}
	if err := json.Unmarshal(body, &stored); err != nil {
		t.Fatal(err)
	}
	if len(stored.Files) != 1 || len(stored.Files[0].ObjectRef) != 1 || stored.Files[0].ObjectRef["path"] != "files/7.jpg" || len(stored.Output) != 1 || stored.Output["path"] != "outputs/12.zip" {
		t.Fatal("snapshot contains a provider-specific storage reference", string(body))
	}
}

func TestObjectPathsAreIndependentAndKeepAcceptedExportPath(t *testing.T) {
	service, _ := NewExportService(&exportReceiptFixture{}, &exportReceiptStore{}, AssetOptions{OutputPrefix: "changed-output/"})
	for _, extension := range []string{".png", ".zip", ".txt"} {
		first, second := NewObjectRef("accepted/", extension), NewObjectRef("accepted/", extension)
		if first == second || !strings.HasPrefix(first.Path, "accepted/") || !strings.HasSuffix(first.Path, extension) || !safePath(first.Path) {
			t.Fatal("new objects did not receive independent relative paths", first, second)
		}
		record := ExportRecord{Task: ExportTask{ID: 12}, Snapshot: Snapshot{Output: &first}}
		got, err := service.outputLocation(record)
		if err != nil || got != first {
			t.Fatal("runtime prefix or task identity replaced the accepted export path", got, err)
		}
	}
}

func TestExportWithoutAcceptedOutputPathFailsBeforeStorageIO(t *testing.T) {
	for _, output := range []*ObjectRef{nil, {}} {
		repository := exportReceiptTestFixture()
		repository.record.Snapshot.Output = output
		store := &exportReceiptStore{}
		service, _ := NewExportService(repository, store, AssetOptions{OutputPrefix: "must-not-fallback/"})
		err := service.Run(context.Background(), repository.record.Task.ID)
		exportErrorMessage(t, err, biz.CodeConflict, "缺少已冻结的文件路径", "重新创建导出")
		if repository.record.Task.Status != "failed" || repository.record.Task.Error == nil || *repository.record.Task.Error != "snapshot_invalid" || repository.cleanupCount != 0 || len(store.refs) != 0 {
			t.Fatal("invalid snapshot accessed storage or did not persist a clear failure", repository.record, store.refs)
		}
	}
}

func TestExportFailureReceiptSurvivesWorkerCancellation(t *testing.T) {
	repository := exportReceiptTestFixture()
	ctx, cancel := context.WithCancel(context.WithValue(context.Background(), "receipt-test", "preserved"))
	defer cancel()
	store := &exportReceiptStore{statError: func() error { cancel(); return context.Canceled }}
	service, _ := NewExportService(repository, store, AssetOptions{})
	if err := service.Run(ctx, 12); !errors.Is(err, context.Canceled) {
		t.Fatal("storage cancellation was hidden", err)
	}
	if repository.record.Task.Status != "failed" || repository.cleanupCount != 1 || len(repository.failureContexts) != 1 {
		t.Fatal("cancelled worker did not persist its failure and cleanup", repository.record.Task.Status)
	}
	receipt := repository.failureContexts[0]
	deadline, ok := receipt.Deadline()
	if !ok || deadline.After(time.Now().Add(5*time.Second)) || receipt.Value("receipt-test") != "preserved" {
		t.Fatal("failure receipt lost its bounded context or attribution values")
	}
}

func TestExportClosedReceiptConnectionRemainsRecoverableWithoutAnotherPut(t *testing.T) {
	repository := exportReceiptTestFixture()
	accepted := NewObjectRef("accepted/", ".txt")
	repository.record.Snapshot.Output = &accepted
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	store := &exportReceiptStore{afterPut: func() error {
		repository.closed = true
		cancel()
		return context.Canceled
	}}
	service, _ := NewExportService(repository, store, AssetOptions{OutputPrefix: "changed-output/"})
	err := service.Run(ctx, 12)
	if !errors.Is(err, context.Canceled) || !errors.Is(err, errExportConnectionClosed) || repository.record.Task.Status != "running" {
		t.Fatal("lost connection was incorrectly committed as a terminal failure", err, repository.record.Task.Status)
	}
	repository.closed, store.afterPut = false, nil
	if err := service.Run(context.Background(), 12); err != nil || repository.record.Task.Status != "succeeded" || store.puts != 1 {
		t.Fatal("queue recovery repeated PUT or failed to commit the recovered object", store.puts, err)
	}
	for _, ref := range store.refs {
		if ref != accepted {
			t.Fatal("queue recovery allocated a different output path", ref, accepted)
		}
	}
}

func TestZIPKeepsTranslatedTextAndDecimalOutputIdentity(t *testing.T) {
	const id int64 = 9007199254740993
	snapshot := Snapshot{ID: id, Files: []ExportFile{{Path: "chapter.txt", Kind: "text", Sources: []ExportSource{
		{Content: "第一行", LineBreakAfter: new(true)}, {Content: "第二行"},
	}}}}
	var output bytes.Buffer
	contentType, err := (&ExportService{}).Build(context.Background(), snapshot, "zip", &output)
	if err != nil || contentType != "application/zip" {
		t.Fatal(contentType, err)
	}
	archive, err := zip.NewReader(bytes.NewReader(output.Bytes()), int64(output.Len()))
	if err != nil {
		t.Fatal(err)
	}
	entries := map[string][]byte{}
	for _, entry := range archive.File {
		body, err := entry.Open()
		if err != nil {
			t.Fatal(err)
		}
		entries[entry.Name], err = io.ReadAll(body)
		body.Close()
		if err != nil {
			t.Fatal(err)
		}
	}
	if string(entries["translated/chapter.txt"]) != "第一行\n第二行" || len(entries["translations.txt"]) == 0 {
		t.Fatal("translation files differ")
	}
	var metadata struct {
		OutputID string `json:"output_id"`
	}
	if err := json.Unmarshal(entries["project.json"], &metadata); err != nil || metadata.OutputID != "9007199254740993" {
		t.Fatal("export identity lost precision", metadata, err)
	}
}

func TestZIPEntriesShareOneContentBudget(t *testing.T) {
	snapshot := Snapshot{Files: []ExportFile{{Path: "chapter.txt", Kind: "text", Sources: []ExportSource{
		{Content: strings.Repeat("translation ", 512)},
	}}}}
	service := &ExportService{}
	var complete bytes.Buffer
	if _, err := service.Build(context.Background(), snapshot, "zip", &complete); err != nil {
		t.Fatal(err)
	}
	archive, err := zip.NewReader(bytes.NewReader(complete.Bytes()), int64(complete.Len()))
	if err != nil {
		t.Fatal(err)
	}
	var total, labels int64
	for _, entry := range archive.File {
		total += int64(entry.UncompressedSize64)
		if entry.Name == "translations.txt" {
			labels = int64(entry.UncompressedSize64)
		}
	}
	if labels == 0 || total <= int64(complete.Len()) {
		t.Fatal("fixture must include translations.txt and fit the compressed budget")
	}
	for _, budget := range []int64{total, total - 1} {
		var output bytes.Buffer
		contentType, err := service.build(context.Background(), snapshot, "zip", &output, budget)
		if budget == total {
			if err != nil || contentType != "application/zip" || !bytes.Equal(output.Bytes(), complete.Bytes()) {
				t.Fatal("exact content budget must produce the complete archive", err)
			}
			continue
		}
		var failure *biz.Error
		if !errors.As(err, &failure) || failure.Code != biz.CodeInvalid || failure.Message != "ZIP content exceeds size limit" {
			t.Fatal("ZIP entries, including translations.txt, did not share the content budget", err)
		}
	}
}

type cancelExportWriter struct {
	bytes.Buffer
	cancel context.CancelFunc
}

func (w *cancelExportWriter) Write(value []byte) (int, error) {
	n, err := w.Buffer.Write(value)
	w.cancel()
	return n, err
}

type cancelOriginalReader struct {
	cancel context.CancelFunc
	reads  int
}

func (r *cancelOriginalReader) Read(value []byte) (int, error) {
	r.reads++
	if r.reads > 1 {
		return 0, io.EOF
	}
	copy(value, "original image")
	r.cancel()
	return len("original image"), nil
}

func TestLabelplusStopsWritingAfterCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	writer := &cancelExportWriter{cancel: cancel}
	snapshot := Snapshot{Files: []ExportFile{{Path: "one.png", Kind: "image", Sources: []ExportSource{{Content: "译文", X: new(0.2), Y: new(0.3), PositionType: new("inside")}}}}}
	_, err := (&ExportService{}).Build(ctx, snapshot, "labelplus", writer)
	if !errors.Is(err, context.Canceled) || strings.Contains(writer.String(), "one.png") || strings.Contains(writer.String(), "译文") {
		t.Fatal("cancelled LabelPlus export kept writing its page content", err, writer.String())
	}
}

func TestZIPOriginalCopyStopsReadingAfterCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	reader := &cancelOriginalReader{cancel: cancel}
	var out bytes.Buffer
	err := addOriginal(ctx, &out, reader)
	if !errors.Is(err, context.Canceled) || reader.reads != 1 {
		t.Fatal("cancelled original copy kept reading storage", reader.reads, err)
	}
}

func exportErrorMessage(t *testing.T, err error, code biz.Code, parts ...string) string {
	t.Helper()
	var failure *biz.Error
	if !errors.As(err, &failure) || failure.Code != code {
		t.Fatalf("wanted unchanged export code %s, got %v", code, err)
	}
	for _, part := range parts {
		if !strings.Contains(failure.Message, part) {
			t.Fatalf("export error omitted useful context %q: %s", part, failure.Message)
		}
	}
	return failure.Message
}

func TestExportAdmissionDistinguishesUnsafeAndDuplicateRealNames(t *testing.T) {
	_, err := prepareSnapshot(Snapshot{Files: []ExportFile{{Path: "../bad.jpg", DisplayName: "封面", Kind: "image"}}}, "labelplus")
	unsafe := exportErrorMessage(t, err, biz.CodeInvalid, "封面", "../bad.jpg", "路径", "文件设置", "更换", "修改显示名不会改变实际文件名")
	_, err = prepareSnapshot(Snapshot{Files: []ExportFile{
		{Path: "same.jpg", DisplayName: "第一页", Kind: "image"},
		{Path: "same.jpg", DisplayName: "第二页", Kind: "image"},
	}}, "labelplus")
	duplicate := exportErrorMessage(t, err, biz.CodeInvalid, "第一页", "第二页", "same.jpg", "重复", "不同文件名", "条目会保留", "移除重复页面")
	if unsafe == duplicate {
		t.Fatal("two distinct export failures were combined into one message")
	}
	value, err := prepareSnapshot(Snapshot{Files: []ExportFile{
		{Path: "first.jpg", DisplayName: "同一个显示名称", Kind: "image"},
		{Path: "second.jpg", DisplayName: "同一个显示名称", Kind: "image"},
	}}, "labelplus")
	if err != nil || len(value.Files) != 2 || value.Files[0].Path != "first.jpg" || value.Files[1].Path != "second.jpg" {
		t.Fatal("display-name collisions changed the actual export path rule", value, err)
	}
}

func TestExportMissingOriginalExplainsZIPAndTXTChoice(t *testing.T) {
	file := ExportFile{Path: "original.jpg", DisplayName: "扉页", Kind: "image"}
	_, err := prepareSnapshot(Snapshot{Files: []ExportFile{file}}, "zip")
	exportErrorMessage(t, err, biz.CodeConflict, "扉页", "原图存储位置", "zip", "核验原图", "更换图片", "txt（LabelPlus）")
	if _, err := prepareSnapshot(Snapshot{Files: []ExportFile{file}}, "labelplus"); err != nil {
		t.Fatal("text-only export gained an original-image requirement", err)
	}
}

func TestExportMarkerErrorLocatesExportOrdinalAndMissingFields(t *testing.T) {
	complete := ExportSource{Content: "译文", X: new(0.2), Y: new(0.3), PositionType: new("inside")}
	for _, row := range []struct {
		name   string
		source ExportSource
		parts  []string
	}{
		{"coordinates", ExportSource{Content: "译文", PositionType: new("inside")}, []string{"标记坐标"}},
		{"one coordinate", ExportSource{Content: "译文", X: new(0.2), PositionType: new("inside")}, []string{"标记坐标"}},
		{"position type", ExportSource{Content: "译文", X: new(0.2), Y: new(0.3)}, []string{"框内/框外类型"}},
		{"both", ExportSource{Content: "译文"}, []string{"标记坐标及框内/框外类型"}},
	} {
		t.Run(row.name, func(t *testing.T) {
			_, err := prepareSnapshot(Snapshot{Files: []ExportFile{{Path: "raw.jpg", DisplayName: "第十页", Kind: "image", Sources: []ExportSource{complete, row.source}}}}, "labelplus")
			parts := append([]string{"第十页", "第 2 个条目", "翻译工作台", "保存修改", "本地未保存的修改不会参与导出"}, row.parts...)
			exportErrorMessage(t, err, biz.CodeConflict, parts...)
		})
	}
	_, err := prepareSnapshot(Snapshot{Files: []ExportFile{{Path: "chapters/1.page.JPG", Kind: "image", Sources: []ExportSource{{Content: "译文"}}}}}, "labelplus")
	message := exportErrorMessage(t, err, biz.CodeConflict, "页面“1.page”", "第 1 个条目")
	if strings.Contains(message, "1.page.JPG") || strings.Contains(message, "chapters/") {
		t.Fatal("legacy snapshot fallback showed extension/path instead of the initial display label", message)
	}
	_, err = prepareSnapshot(Snapshot{Files: []ExportFile{{Path: "raw.jpg", DisplayName: "工作台页", Kind: "image", Sources: []ExportSource{
		{DisplayOrder: 2, Content: "译文", X: new(0.2), Y: new(0.3), PositionType: new("inside")},
		{DisplayOrder: 7, Content: "缺少标记的译文"},
	}}}}, "labelplus")
	message = exportErrorMessage(t, err, biz.CodeConflict, "工作台页", "第 7 个条目")
	if strings.Contains(message, "第 2 个条目") {
		t.Fatal("filtered export ordinal replaced the actual workbench row number", message)
	}
}

type exportOriginalReader struct {
	asset Asset
	err   error
	reads int
}

func (r *exportOriginalReader) Asset(context.Context, int64) (Asset, error) {
	r.reads++
	return r.asset, r.err
}

func TestExportOriginalFailureKeepsAssetAccessPolicyAndCause(t *testing.T) {
	file := ExportFile{Path: "real.jpg", DisplayName: "正文页", Kind: "image", AssetID: new(int64(7)), ObjectRef: &ObjectRef{Path: "images/real.jpg"}}
	snapshot := Snapshot{Files: []ExportFile{file}}
	permission := &biz.Error{Code: biz.CodeForbidden, Reason: "asset_access_denied", Message: "Permission denied"}
	reader := &exportOriginalReader{err: permission}
	err := checkOriginalAccess(context.Background(), reader, snapshot, "zip")
	exportErrorMessage(t, err, biz.CodeForbidden, "正文页", "原图无法读取", "更换图片", "txt（LabelPlus）")
	var failure *biz.Error
	if !errors.Is(err, permission) || !errors.As(err, &failure) || failure.Reason != permission.Reason || reader.reads != 1 {
		t.Fatal("export context changed the original permission result or lost its cause", err, reader.reads)
	}
	reader = &exportOriginalReader{asset: Asset{Status: "archived", AccessState: "open", Purpose: "source_image"}}
	err = checkOriginalAccess(context.Background(), reader, snapshot, "zip")
	exportErrorMessage(t, err, biz.CodeConflict, "正文页", "原图已失效或不可访问", "重新创建导出")
	reader = &exportOriginalReader{asset: Asset{Status: "ready", AccessState: "open", Purpose: "source_image"}}
	if err := checkOriginalAccess(context.Background(), reader, snapshot, "zip"); err != nil || reader.reads != 1 {
		t.Fatal("available original no longer passes the existing asset rule", err)
	}
	reader = &exportOriginalReader{err: permission}
	if err := checkOriginalAccess(context.Background(), reader, snapshot, "labelplus"); err != nil || reader.reads != 0 {
		t.Fatal("LabelPlus gained an original access check", err)
	}
	file.AssetID = nil
	err = checkOriginalAccess(context.Background(), reader, Snapshot{Files: []ExportFile{file}}, "zip")
	exportErrorMessage(t, err, biz.CodeConflict, "正文页", "缺少原图记录")
	if reader.reads != 0 {
		t.Fatal("missing original identity still attempted an asset read")
	}
}

func TestExportOptionsAndMissingStoreExplainHowToProceed(t *testing.T) {
	_, err := normalizeExport(ExportInput{Mode: "unknown"})
	exportErrorMessage(t, err, biz.CodeInvalid, "译文来源", "已保存", "已校对")
	_, err = normalizeExport(ExportInput{Format: "unknown"})
	exportErrorMessage(t, err, biz.CodeInvalid, "导出格式", "zip", "txt（LabelPlus）")
	defaults, err := normalizeExport(ExportInput{})
	if err != nil || defaults.Mode != "draft" || defaults.Format != "labelplus" {
		t.Fatal("explaining options changed existing defaults", defaults, err)
	}
	service, err := NewExportService(exportReceiptTestFixture(), nil, AssetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.Create(context.Background(), biz.Actor{ID: 11}, 10, "request", ExportInput{})
	exportErrorMessage(t, err, biz.CodeUnavailable, "存储服务尚未配置", "联系管理员")
	exportErrorMessage(t, service.Run(context.Background(), 12), biz.CodeUnavailable, "存储服务尚未配置", "联系管理员")
	exportErrorMessage(t, service.Cleanup(context.Background(), 12, ObjectRef{}), biz.CodeUnavailable, "存储服务尚未配置", "联系管理员")
}
