package delivery

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/tasks"
)

func exportTestBuffer(t *testing.T) ArtifactBufferFactory {
	t.Helper()
	return func() (ArtifactBuffer, error) {
		return os.CreateTemp(t.TempDir(), "artifact-*")
	}
}

func safePath(value string) bool {
	if value == "" || path.IsAbs(value) || strings.ContainsAny(value, "\\\x00\r\n") {
		return false
	}
	for _, part := range strings.Split(value, "/") {
		if part == "" || part == "." || part == ".." {
			return false
		}
	}
	return true
}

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
	body      []byte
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
func (s *exportReceiptStore) Put(_ context.Context, ref ObjectRef, body io.Reader, metadata PutMetadata) (ObjectMetadata, error) {
	s.refs = append(s.refs, ref)
	s.puts++
	var err error
	if s.body, err = io.ReadAll(body); err != nil {
		return ObjectMetadata{}, err
	}
	s.exists = true
	s.meta = ObjectMetadata{Size: metadata.Size, ContentType: metadata.ContentType, Checksum: metadata.Checksum}
	if s.afterPut != nil {
		return ObjectMetadata{}, s.afterPut()
	}
	return s.meta, nil
}

func exportReceiptTestFixture() *exportReceiptFixture {
	output := ObjectRef{Path: "outputs/12.txt"}
	return &exportReceiptFixture{record: ExportRecord{Task: ExportTask{Base: tasks.Base{ID: 12, ProjectID: 10, InitiatedBy: 11, Status: "queued"},
		Format: "labelplus"}, Snapshot: Snapshot{Output: &output}}}
}

type trackedExportBuffer struct {
	ArtifactBuffer
	closes     int
	writeError error
}

func (b *trackedExportBuffer) Close() error {
	b.closes++
	return b.ArtifactBuffer.Close()
}

func (b *trackedExportBuffer) Write(body []byte) (int, error) {
	if b.writeError != nil {
		return 0, b.writeError
	}
	return b.ArtifactBuffer.Write(body)
}

func TestExportRunReleasesItsBufferAfterSuccessAndFailure(t *testing.T) {
	for _, outcome := range []string{"success", "build failure", "storage failure"} {
		t.Run(outcome, func(t *testing.T) {
			repository := exportReceiptTestFixture()
			repository.record.Task.Format = "zip"
			const content = "第一行\r\n第二行\n"
			repository.record.Snapshot.Pages = []ExportPage{{Path: "chapter.txt", Kind: "text", Sources: []ExportSource{{Content: content}}}}
			store := &exportReceiptStore{}
			underlying, err := exportTestBuffer(t)()
			if err != nil {
				t.Fatal(err)
			}
			buffer := &trackedExportBuffer{ArtifactBuffer: underlying}
			failure := errors.New("synthetic artifact failure")
			if outcome == "build failure" {
				buffer.writeError = failure
			} else if outcome == "storage failure" {
				store.statError = func() error { return failure }
			}
			service, err := NewExportService(repository, store, func() (ArtifactBuffer, error) { return buffer, nil }, AssetOptions{})
			if err != nil {
				t.Fatal(err)
			}
			err = service.Run(context.Background(), repository.record.Task.ID)
			if buffer.closes != 1 {
				t.Fatal("artifact buffer was not released exactly once", buffer.closes)
			}
			if outcome != "success" {
				if !errors.Is(err, failure) || repository.record.Task.Status != "failed" || store.puts != 0 {
					t.Fatal("failure was not recorded before release", repository.record.Task.Status, store.puts, err)
				}
				return
			}
			if err != nil || repository.record.Task.Status != "succeeded" || store.puts != 1 || int64(len(store.body)) != store.meta.Size {
				t.Fatal("artifact was not published", repository.record.Task.Status, store.puts, err)
			}
			archive, err := zip.NewReader(bytes.NewReader(store.body), int64(len(store.body)))
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, entry := range archive.File {
				if entry.Name != "translated/chapter.txt" {
					continue
				}
				body, err := entry.Open()
				if err != nil {
					t.Fatal(err)
				}
				got, err := io.ReadAll(body)
				closeErr := body.Close()
				if err != nil || closeErr != nil || string(got) != content {
					t.Fatal("published ZIP changed the user text", string(got), err, closeErr)
				}
				found = true
			}
			if !found {
				t.Fatal("published ZIP omitted the translated text")
			}
		})
	}
}

func TestExportBufferFailureProducesNoPublishedArtifact(t *testing.T) {
	repository := exportReceiptTestFixture()
	store := &exportReceiptStore{}
	failure := errors.New("scratch space unavailable")
	service, err := NewExportService(repository, store, func() (ArtifactBuffer, error) { return nil, failure }, AssetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := service.Run(context.Background(), repository.record.Task.ID); !errors.Is(err, failure) || repository.record.Task.Status != "failed" || store.puts != 0 || len(store.refs) != 0 {
		t.Fatal("buffer failure accessed artifact storage", repository.record.Task.Status, store.puts, store.refs, err)
	}
}

func TestSnapshotStoresOnlyProviderNeutralPaths(t *testing.T) {
	snapshot := Snapshot{
		Pages:  []ExportPage{{Path: "page.jpg", ObjectRef: &ObjectRef{Path: "files/7.jpg"}}},
		Output: &ObjectRef{Path: "outputs/12.zip"},
	}
	body, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	var stored struct {
		Pages []struct {
			ObjectRef map[string]string `json:"object_ref"`
		} `json:"pages"`
		Output map[string]string `json:"output"`
	}
	if err := json.Unmarshal(body, &stored); err != nil {
		t.Fatal(err)
	}
	if len(stored.Pages) != 1 || len(stored.Pages[0].ObjectRef) != 1 || stored.Pages[0].ObjectRef["path"] != "files/7.jpg" || len(stored.Output) != 1 || stored.Output["path"] != "outputs/12.zip" {
		t.Fatal("snapshot contains a provider-specific storage reference", string(body))
	}
}

func TestObjectPathsAreIndependentAndKeepAcceptedExportPath(t *testing.T) {
	service, _ := NewExportService(&exportReceiptFixture{}, &exportReceiptStore{}, exportTestBuffer(t), AssetOptions{OutputPrefix: "changed-output/"})
	for _, extension := range []string{".png", ".zip", ".txt"} {
		first, second := NewObjectRef("accepted/", extension), NewObjectRef("accepted/", extension)
		if first == second || !strings.HasPrefix(first.Path, "accepted/") || !strings.HasSuffix(first.Path, extension) || !safePath(first.Path) {
			t.Fatal("new objects did not receive independent relative paths", first, second)
		}
		record := ExportRecord{Task: ExportTask{Base: tasks.Base{ID: 12}}, Snapshot: Snapshot{Output: &first}}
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
		service, _ := NewExportService(repository, store, exportTestBuffer(t), AssetOptions{OutputPrefix: "must-not-fallback/"})
		err := service.Run(context.Background(), repository.record.Task.ID)
		exportErrorMessage(t, err, biz.CodeConflict, "缺少已冻结的文件路径", "重新创建导出")
		if repository.record.Task.Status != "failed" || repository.cleanupCount != 0 || len(store.refs) != 0 {
			t.Fatal("invalid snapshot accessed storage or did not persist a clear failure", repository.record, store.refs)
		}
	}
}

func TestExportFailureReceiptSurvivesWorkerCancellation(t *testing.T) {
	repository := exportReceiptTestFixture()
	ctx, cancel := context.WithCancel(context.WithValue(context.Background(), "receipt-test", "preserved"))
	defer cancel()
	store := &exportReceiptStore{statError: func() error { cancel(); return context.Canceled }}
	service, _ := NewExportService(repository, store, exportTestBuffer(t), AssetOptions{})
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
	service, _ := NewExportService(repository, store, exportTestBuffer(t), AssetOptions{OutputPrefix: "changed-output/"})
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

func TestZIPKeepsTranslatedTextLineBreaksAndDecimalOutputIdentity(t *testing.T) {
	const id int64 = 9007199254740993
	snapshot := Snapshot{ID: id, Pages: []ExportPage{{Path: "chapter.txt", Kind: "text", Sources: []ExportSource{
		{Content: "第一行\n\n第二行\r\n"}, {Content: "第三行"}, {Content: "紧接第三行"},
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
	if string(entries["translated/chapter.txt"]) != "第一行\n\n第二行\r\n第三行紧接第三行" || len(entries["translations.txt"]) == 0 {
		t.Fatal("translation files differ")
	}
	var metadata struct {
		OutputID string `json:"output_id"`
	}
	if err := json.Unmarshal(entries["project.json"], &metadata); err != nil || metadata.OutputID != "9007199254740993" {
		t.Fatal("export identity lost precision", metadata, err)
	}
}

func TestLabelplusMatchesMoeflowWireFormat(t *testing.T) {
	// This mirrors moeflow's test_to_labelplus fixture and its two parsers: a
	// version/group header, real relative filenames and normalized coordinates.
	// Marked empty entries retain their position; unmarked empty entries are skipped.
	snapshot := Snapshot{Pages: []ExportPage{
		{Path: "file0.png", Kind: "image"},
		{Path: "file1.png", Kind: "image", Sources: []ExportSource{
			{Content: "f1t1-new", X: new(0.11111), Y: new(0.22222), PositionType: new("inside")},
			{Content: "f1t2-select", X: new(0.99999), Y: new(0.123456789), PositionType: new("inside")},
			{X: new(1.0), Y: new(0.0), PositionType: new("inside")},
			{},
			{Content: "一行\n\n二行\r\n三行\r四行", X: new(0.00001), Y: new(1.0), PositionType: new("outside")},
		}},
		{Path: "f1/f2/file2.jpg", Kind: "image", Sources: []ExportSource{
			{Content: "f2t1-proofread", X: new(0.0), Y: new(0.0), PositionType: new("inside")},
			{Content: "f2t2", X: new(0.0), Y: new(0.0), PositionType: new("inside")},
		}},
		{Path: "file3.txt", Kind: "text", Sources: []ExportSource{{Content: "f3t1"}, {Content: "f3t2"}}},
	}}
	want := "1,0\r\n-\r\n框内\r\n框外\r\n-\r\n可使用 LabelPlus Photoshop 脚本导入 psd 中\r\n" +
		">>>>>>>>[file0.png]<<<<<<<<\r\n" +
		">>>>>>>>[file1.png]<<<<<<<<\r\n" +
		"----------------[1]----------------[0.11111,0.22222,1]\r\nf1t1-new\r\n" +
		"----------------[2]----------------[0.99999,0.123456789,1]\r\nf1t2-select\r\n" +
		"----------------[3]----------------[1.0,0.0,1]\r\n\r\n" +
		"----------------[5]----------------[1e-05,1.0,2]\r\n一行\r\n\r\n二行\r\n三行\r\n四行\r\n" +
		">>>>>>>>[f1/f2/file2.jpg]<<<<<<<<\r\n" +
		"----------------[1]----------------[0.0,0.0,1]\r\nf2t1-proofread\r\n" +
		"----------------[2]----------------[0.0,0.0,1]\r\nf2t2\r\n"
	var output bytes.Buffer
	contentType, err := (&ExportService{}).Build(context.Background(), snapshot, "labelplus", &output)
	if err != nil || contentType != "text/plain; charset=utf-8" || output.String() != want {
		t.Fatalf("moeflow LabelPlus byte format differs: %v, %q", err, output.String())
	}
}

type originalBytesStore struct {
	ObjectStore
	objects map[string][]byte
	opens   []string
	closed  int
}

func (s *originalBytesStore) Open(_ context.Context, ref ObjectRef) (io.ReadCloser, error) {
	value, ok := s.objects[ref.Path]
	if !ok {
		return nil, ErrObjectMissing
	}
	s.opens = append(s.opens, ref.Path)
	return &originalBytesReader{Reader: bytes.NewReader(value), store: s}, nil
}

type originalBytesReader struct {
	io.Reader
	store *originalBytesStore
}

func (r *originalBytesReader) Close() error { r.store.closed++; return nil }

func TestZIPIncludesUploadedTextWithoutChangingTranslationBytes(t *testing.T) {
	store := &originalBytesStore{objects: map[string][]byte{
		"raw-image": {0xff, 0xd8, 0x00, 0xff, 0xd9},
		"raw-text":  []byte("原文\r\n第二行\n\n"),
	}}
	snapshot := Snapshot{Pages: []ExportPage{
		{Path: "chapter/page.jpg", Kind: "image", ObjectRef: &ObjectRef{Path: "raw-image"}},
		{Path: "chapter/story.txt", Kind: "text", ObjectRef: &ObjectRef{Path: "raw-text"}, Sources: []ExportSource{{Content: "第一条\n"}, {Content: "第二条"}}},
		{Path: "manual.txt", Kind: "text", Sources: []ExportSource{{Content: "手工正文"}}},
	}}
	var output bytes.Buffer
	if _, err := (&ExportService{store: store}).Build(context.Background(), snapshot, "zip", &output); err != nil {
		t.Fatal(err)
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
	for name, want := range map[string][]byte{
		"images/chapter/page.jpg":      store.objects["raw-image"],
		"originals/chapter/story.txt":  store.objects["raw-text"],
		"translated/chapter/story.txt": []byte("第一条\n第二条"),
		"translated/manual.txt":        []byte("手工正文"),
	} {
		if !bytes.Equal(entries[name], want) {
			t.Fatal("uploaded original or translation bytes were lost", name, entries[name])
		}
	}
	if len(entries) != 6 || store.closed != 2 || len(store.opens) != 2 {
		t.Fatal("ZIP lost an entry or did not close exactly the originals it read", len(entries), store)
	}
	labels := string(entries["translations.txt"])
	if !strings.Contains(labels, ">>>>>>>>[chapter/page.jpg]<<<<<<<<") || strings.Contains(labels, "story.txt") || strings.Contains(labels, "manual.txt") {
		t.Fatal("LabelPlus incorrectly includes files outside its image format", labels)
	}
}

type zeroExportReader struct{}

func (zeroExportReader) Read(value []byte) (int, error) {
	clear(value)
	return len(value), nil
}

type largeOriginalStore struct {
	ObjectStore
	size int64
}

func (s *largeOriginalStore) Open(context.Context, ObjectRef) (io.ReadCloser, error) {
	return io.NopCloser(io.LimitReader(zeroExportReader{}, s.size)), nil
}

func TestZIPStreamsPastFormerImageAndTotalContentLimits(t *testing.T) {
	const imageSize = 32*1024*1024 + 1
	snapshot := Snapshot{Pages: make([]ExportPage, 9)}
	for i := range snapshot.Pages {
		snapshot.Pages[i] = ExportPage{Path: "page-" + strconv.Itoa(i) + ".jpg", Kind: "image", ObjectRef: &ObjectRef{Path: "original"}}
	}
	service := &ExportService{store: &largeOriginalStore{size: imageSize}}
	var output bytes.Buffer
	contentType, err := service.Build(context.Background(), snapshot, "zip", &output)
	if err != nil || contentType != "application/zip" {
		t.Fatal(contentType, err)
	}
	archive, err := zip.NewReader(bytes.NewReader(output.Bytes()), int64(output.Len()))
	if err != nil {
		t.Fatal(err)
	}
	var total int64
	images := 0
	for _, entry := range archive.File {
		if strings.HasPrefix(entry.Name, "images/") {
			if entry.UncompressedSize64 != imageSize {
				t.Fatal("an original was truncated at the former image limit", entry.Name, entry.UncompressedSize64)
			}
			images++
			total += int64(entry.UncompressedSize64)
		}
	}
	if images != 9 || total <= 256*1024*1024 {
		t.Fatal("the archive did not pass the former aggregate content limit", images, total)
	}
}

type exportByteCounter int64

func (w *exportByteCounter) Write(value []byte) (int, error) {
	*w += exportByteCounter(len(value))
	return len(value), nil
}

func TestExportWriterHasNoFixedTotalSizeLimit(t *testing.T) {
	var total exportByteCounter
	writer := &exportWriter{ctx: context.Background(), dst: &total}
	chunk := make([]byte, 64*1024)
	for i := 0; i <= 4096; i++ {
		if _, err := writer.Write(chunk); err != nil {
			t.Fatal("export output hit the removed 256 MiB limit", err)
		}
	}
	if total <= 256*1024*1024 {
		t.Fatal("the output did not pass the former total size limit", total)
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
	snapshot := Snapshot{Pages: []ExportPage{{Path: "one.png", Kind: "image", Sources: []ExportSource{{Content: "译文", X: new(0.2), Y: new(0.3), PositionType: new("inside")}}}}}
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

func TestExportNamesAreSafeAndResolveRealNameCollisions(t *testing.T) {
	original := Snapshot{Pages: []ExportPage{
		{Path: "same.jpg", DisplayName: "第一页", Kind: "image"},
		{Path: "same.jpg", DisplayName: "第二页", Kind: "image"},
		{Path: "same (2).jpg", Kind: "image"},
		{Path: "same.jpg", Kind: "image"},
	}}
	prepared, err := prepareSnapshot(original, "labelplus")
	if err != nil {
		t.Fatal("real-name collisions still prevent an export", err)
	}
	for i, expected := range []string{"same.jpg", "same (3).jpg", "same (2).jpg", "same (4).jpg"} {
		if prepared.Pages[i].Path != expected {
			t.Fatal("export name resolution overwrote another page", prepared.Pages)
		}
	}
	if original.Pages[1].Path != "same.jpg" || original.Pages[3].Path != "same.jpg" {
		t.Fatal("export name resolution changed the original snapshot")
	}
	for _, name := range []string{"../bad.jpg", "/etc/page.jpg", "C:\\folder\\page.jpg", "folder//./../page.jpg", "bad\r\nname.jpg", "\x00", ""} {
		prepared, err := prepareSnapshot(Snapshot{Pages: []ExportPage{{Path: name, Kind: "image"}}}, "labelplus")
		if err != nil || !safePath(prepared.Pages[0].Path) || strings.Contains(prepared.Pages[0].Path, ":") {
			t.Fatal("export output retained an unsafe name", name, prepared, err)
		}
	}
	value, err := prepareSnapshot(Snapshot{Pages: []ExportPage{
		{Path: "first.jpg", DisplayName: "同一个显示名称", Kind: "image"},
		{Path: "second.jpg", DisplayName: "同一个显示名称", Kind: "image"},
	}}, "labelplus")
	if err != nil || len(value.Pages) != 2 || value.Pages[0].Path != "first.jpg" || value.Pages[1].Path != "second.jpg" {
		t.Fatal("display-name collisions changed the actual export path rule", value, err)
	}
}

func TestLabelplusIgnoresTextPagePathsAndKeepsOriginalEntryNumbers(t *testing.T) {
	snapshot := Snapshot{Pages: []ExportPage{
		{Path: "../not-consumed.txt", Kind: "text"},
		{Path: "../not-consumed.txt", Kind: "text"},
		{Path: "page.jpg", Kind: "image", Sources: []ExportSource{
			{SourceID: 1, DisplayOrder: 2, Requirement: "required"},
			{SourceID: 2, DisplayOrder: 7, Content: "译文", X: new(0.2), Y: new(0.3), PositionType: new("inside")},
			{SourceID: 3, Requirement: "required"},
			{SourceID: 4, Content: "末尾", X: new(0.4), Y: new(0.5), PositionType: new("outside")},
		}},
	}}
	prepared, err := prepareSnapshot(snapshot, "labelplus")
	if err != nil || len(prepared.Warnings) != 2 {
		t.Fatal("unconsumed paths or empty unmarked translations blocked LabelPlus", prepared, err)
	}
	var output bytes.Buffer
	if _, err := (&ExportService{}).Build(context.Background(), snapshot, "labelplus", &output); err != nil {
		t.Fatal(err)
	}
	labels := output.String()
	if strings.Contains(labels, "not-consumed") || !strings.Contains(labels, "----------------[7]----------------") || !strings.Contains(labels, "----------------[4]----------------") || strings.Contains(labels, "----------------[1]----------------") || strings.Contains(labels, "----------------[3]----------------") {
		t.Fatal("skipping empty translations changed the saved entry numbering", labels)
	}
}

func TestZIPUsesTheSameResolvedNamesForOriginalsAndLabelplus(t *testing.T) {
	snapshot := Snapshot{Pages: []ExportPage{
		{Path: "../same.jpg", Kind: "image", ObjectRef: &ObjectRef{Path: "original-one"}, Sources: []ExportSource{
			{Content: "第一条", X: new(0.2), Y: new(0.3), PositionType: new("inside")},
		}},
		{Path: "same.jpg", Kind: "image", ObjectRef: &ObjectRef{Path: "original-two"}, Sources: []ExportSource{
			{SourceID: 22, Requirement: "required"},
			{Content: "第二条", X: new(0.4), Y: new(0.5), PositionType: new("outside")},
		}},
	}}
	var output bytes.Buffer
	service := &ExportService{store: &largeOriginalStore{size: 1}}
	if _, err := service.Build(context.Background(), snapshot, "zip", &output); err != nil {
		t.Fatal(err)
	}
	archive, err := zip.NewReader(bytes.NewReader(output.Bytes()), int64(output.Len()))
	if err != nil {
		t.Fatal(err)
	}
	entries := map[string][]byte{}
	for _, entry := range archive.File {
		if !safePath(entry.Name) {
			t.Fatal("ZIP contains a dangerous extraction path", entry.Name)
		}
		if _, duplicate := entries[entry.Name]; duplicate {
			t.Fatal("ZIP contains duplicate extraction paths", entry.Name)
		}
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
	labels := string(entries["translations.txt"])
	for _, name := range []string{"same.jpg", "same (2).jpg"} {
		if len(entries["images/"+name]) != 1 || !strings.Contains(labels, ">>>>>>>>["+name+"]<<<<<<<<") {
			t.Fatal("LabelPlus refers to a different original name than the ZIP", name, labels)
		}
	}
	if !strings.Contains(string(entries["errors.txt"]), "same (2).jpg <22> missing_translation") {
		t.Fatal("an empty unmarked entry lost its missing-translation warning", string(entries["errors.txt"]))
	}
}

func TestExportMissingOriginalExplainsZIPAndTXTChoice(t *testing.T) {
	file := ExportPage{Path: "original.jpg", DisplayName: "扉页", Kind: "image"}
	_, err := prepareSnapshot(Snapshot{Pages: []ExportPage{file}}, "zip")
	exportErrorMessage(t, err, biz.CodeConflict, "扉页", "原图存储位置", "zip", "核验原图", "更换图片", "txt（LabelPlus）")
	var failure *biz.Error
	if !errors.As(err, &failure) || failure.Reason != biz.ReasonExportOriginalUnavailable {
		t.Fatal("missing original lacks a stable public reason", err)
	}
	if _, err := prepareSnapshot(Snapshot{Pages: []ExportPage{file}}, "labelplus"); err != nil {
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
			_, err := prepareSnapshot(Snapshot{Pages: []ExportPage{{Path: "raw.jpg", DisplayName: "第十页", Kind: "image", Sources: []ExportSource{complete, row.source}}}}, "labelplus")
			parts := append([]string{"第十页", "第 2 个条目", "翻译工作台", "保存修改", "本地未保存的修改不会参与导出"}, row.parts...)
			exportErrorMessage(t, err, biz.CodeConflict, parts...)
			var failure *biz.Error
			if !errors.As(err, &failure) || failure.Reason != biz.ReasonExportMarkerRequired {
				t.Fatal("missing marker lacks a stable public reason", err)
			}
		})
	}
	_, err := prepareSnapshot(Snapshot{Pages: []ExportPage{{Path: "chapters/1.page.JPG", Kind: "image", Sources: []ExportSource{{Content: "译文"}}}}}, "labelplus")
	message := exportErrorMessage(t, err, biz.CodeConflict, "页面“1.page”", "第 1 个条目")
	if strings.Contains(message, "1.page.JPG") || strings.Contains(message, "chapters/") {
		t.Fatal("legacy snapshot fallback showed extension/path instead of the initial display label", message)
	}
	_, err = prepareSnapshot(Snapshot{Pages: []ExportPage{{Path: "raw.jpg", DisplayName: "工作台页", Kind: "image", Sources: []ExportSource{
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
	file := ExportPage{Path: "real.jpg", DisplayName: "正文页", Kind: "image", AssetID: new(int64(7)), ObjectRef: &ObjectRef{Path: "images/real.jpg"}}
	snapshot := Snapshot{Pages: []ExportPage{file}}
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
	err = checkOriginalAccess(context.Background(), reader, Snapshot{Pages: []ExportPage{file}}, "zip")
	exportErrorMessage(t, err, biz.CodeConflict, "正文页", "缺少原图记录")
	if reader.reads != 0 {
		t.Fatal("missing original identity still attempted an asset read")
	}
}

func TestExportIncludesEveryUploadedOriginalUnderTheSameAccessPolicy(t *testing.T) {
	for _, kind := range []string{"text"} {
		t.Run(kind, func(t *testing.T) {
			_, purpose, label := exportOriginalKind(kind)
			file := ExportPage{Path: "reference.dat", DisplayName: "参考资料", Kind: kind, AssetID: new(int64(7)), ObjectRef: &ObjectRef{Path: "files/7"}}
			reader := &exportOriginalReader{asset: Asset{Status: "ready", AccessState: "open", Purpose: purpose}}
			if err := checkOriginalAccess(context.Background(), reader, Snapshot{Pages: []ExportPage{file}}, "zip"); err != nil || reader.reads != 1 {
				t.Fatal("uploaded non-image original was excluded from access validation", err, reader.reads)
			}
			reader.asset.AccessState = "restricted"
			exportErrorMessage(t, checkOriginalAccess(context.Background(), reader, Snapshot{Pages: []ExportPage{file}}, "zip"), biz.CodeConflict, "参考资料", label, "不可访问", "重新上传")
			reader.reads = 0
			if err := checkOriginalAccess(context.Background(), reader, Snapshot{Pages: []ExportPage{file}}, "labelplus"); err != nil || reader.reads != 0 {
				t.Fatal("non-image originals restricted LabelPlus", err, reader.reads)
			}
			file.ObjectRef = nil
			_, err := prepareSnapshot(Snapshot{Pages: []ExportPage{file}}, "zip")
			exportErrorMessage(t, err, biz.CodeConflict, "参考资料", label, "存储位置", "重新上传")
		})
	}
	reader := &exportOriginalReader{}
	manual := Snapshot{Pages: []ExportPage{{Path: "manual.txt", Kind: "text", Sources: []ExportSource{{Content: "译文"}}}}}
	if err := checkOriginalAccess(context.Background(), reader, manual, "zip"); err != nil || reader.reads != 0 {
		t.Fatal("manual text page gained an uploaded-original requirement", err, reader.reads)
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
	service, err := NewExportService(exportReceiptTestFixture(), nil, exportTestBuffer(t), AssetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.Create(context.Background(), biz.Actor{ID: 11}, 10, ExportInput{})
	exportErrorMessage(t, err, biz.CodeUnavailable, "存储服务尚未配置", "联系管理员")
	exportErrorMessage(t, service.Run(context.Background(), 12), biz.CodeUnavailable, "存储服务尚未配置", "联系管理员")
	exportErrorMessage(t, service.Cleanup(context.Background(), 12, ObjectRef{}), biz.CodeUnavailable, "存储服务尚未配置", "联系管理员")
}

type retryExportFixture struct {
	*exportReceiptFixture
	successors    map[string]ExportRecord
	groups        map[string]int64
	records       []tasks.Record
	queued        int
	current       Snapshot
	retryInput    Snapshot
	freezeInput   ExportInput
	freezeProject int64
	freezeCalls   int
	freezeErr     error
}

func (r *retryExportFixture) Freeze(_ context.Context, projectID int64, input ExportInput) (Snapshot, error) {
	r.freezeCalls++
	r.freezeProject, r.freezeInput = projectID, input
	return r.current, r.freezeErr
}

func (r *retryExportFixture) RetryExport(_ context.Context, original ExportRecord, actorID int64, snapshot Snapshot) (ExportTask, error) {
	task := original.Task
	task.ID = int64(13 + len(r.successors))
	task.InitiatedBy = actorID
	task.Status = "queued"
	task.RetryCount++
	task.ArtifactAssetID = nil
	task.StorageBytes = 0
	key := strconv.FormatInt(task.ID, 10)
	r.retryInput = snapshot
	r.successors[key] = ExportRecord{Task: task, Snapshot: Snapshot{Output: snapshot.Output}}
	r.queued++
	return task, nil
}
func (r *retryExportFixture) WithinExport(ctx context.Context, _ int64, run func(ExportWriter) error) error {
	return run(r)
}

func TestExportRetryCreatesIndependentTaskFromCurrentSavedContent(t *testing.T) {
	f := &retryExportFixture{exportReceiptFixture: exportReceiptTestFixture(), successors: map[string]ExportRecord{}, groups: map[string]int64{}}
	f.record.Task.Status = "failed"
	f.current = Snapshot{Project: SnapshotProject{ID: 10, Name: "current title"}, Pages: []ExportPage{{PageID: 18, Path: "page.png", Sources: []ExportSource{{SourceID: 21, Content: "current saved text"}}}}}
	f.record.Snapshot.Project = SnapshotProject{ID: 10, Name: "accepted title"}
	f.record.Snapshot.Pages = []ExportPage{{PageID: 18, Path: "page.png", Sources: []ExportSource{{SourceID: 21, Content: "accepted text"}}}}
	before, _ := json.Marshal(f.record)
	service, err := NewExportService(f, &exportReceiptStore{}, exportTestBuffer(t), AssetOptions{OutputPrefix: "new-output/"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.Retry(context.Background(), biz.Actor{ID: 99}, 12); err == nil || f.queued != 0 || f.freezeCalls != 0 {
		t.Fatal("unauthorized retry read content or admitted a task", err)
	}
	successor, err := service.Retry(context.Background(), biz.Actor{ID: 11}, 12)
	if err != nil || successor.ID == 12 || successor.RetryCount != 1 || successor.Status != "queued" || f.queued != 1 {
		t.Fatal("retry did not admit its own task", successor, err)
	}
	saved := f.successors[strconv.FormatInt(successor.ID, 10)]
	oldAfter, _ := json.Marshal(f.record)
	if !bytes.Equal(before, oldAfter) || saved.Snapshot.Output == nil || saved.Snapshot.Output.Path == f.record.Snapshot.Output.Path || !strings.HasPrefix(saved.Snapshot.Output.Path, "new-output/") || len(saved.Snapshot.Pages) != 0 || saved.Snapshot.Project.ID != 0 {
		t.Fatal("retry mutated prior task, persisted body, or reused the prior output", saved)
	}
	if f.freezeCalls != 1 || f.freezeProject != f.record.Task.ProjectID || f.freezeInput.Mode != f.record.Task.Mode || f.freezeInput.Format != f.record.Task.Format || !reflect.DeepEqual(f.freezeInput.ScopePageID, f.record.Task.ScopePageID) || !reflect.DeepEqual(f.retryInput.Pages, f.current.Pages) || !reflect.DeepEqual(f.retryInput.Project, f.current.Project) {
		t.Fatal("retry did not read current saved content for its original operation and target", f.freezeInput, f.retryInput)
	}
	if again, err := service.Retry(context.Background(), biz.Actor{ID: 11}, 12); err != nil || again.ID == successor.ID || f.queued != 2 {
		t.Fatal("repeated request did not create independent retry", again, err)
	}
	another, err := service.Retry(context.Background(), biz.Actor{ID: 11}, 12)
	if err != nil || another.ID == successor.ID || another.RetryCount != 1 || f.queued != 3 || f.successors[strconv.FormatInt(another.ID, 10)].Snapshot.Output.Path == saved.Snapshot.Output.Path {
		t.Fatal("separate retry reused task or artifact identity", another, err)
	}
	f.record = f.successors[strconv.FormatInt(another.ID, 10)]
	f.record.Task.Status = "failed"
	third, err := service.Retry(context.Background(), biz.Actor{ID: 11}, another.ID)
	if err != nil || third.RetryCount != 2 || third.ID == another.ID {
		t.Fatal("retry count did not follow the copied input", third, err)
	}
	f.record.Task.Status = "succeeded"
	if _, err = service.Retry(context.Background(), biz.Actor{ID: 11}, another.ID); err == nil {
		t.Fatal("completed export admitted retry")
	}
}
