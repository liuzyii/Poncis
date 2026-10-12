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
func (r *exportReceiptFixture) FailExport(ctx context.Context, _ int64, _ string, _ ObjectRef) error {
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
	r.cleanupCount++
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
	statError func() error
	afterPut  func() error
}

func (s *exportReceiptStore) Stat(context.Context, ObjectRef) (ObjectMetadata, error) {
	if s.statError != nil {
		return ObjectMetadata{}, s.statError()
	}
	if !s.exists {
		return ObjectMetadata{}, ErrObjectMissing
	}
	return s.meta, nil
}
func (s *exportReceiptStore) Put(_ context.Context, _ ObjectRef, _ io.Reader, metadata PutMetadata) (ObjectMetadata, error) {
	s.puts++
	s.exists = true
	s.meta = ObjectMetadata{Size: metadata.Size, ContentType: metadata.ContentType, Checksum: metadata.Checksum}
	if s.afterPut != nil {
		return ObjectMetadata{}, s.afterPut()
	}
	return s.meta, nil
}

func exportReceiptTestFixture() *exportReceiptFixture {
	output := ObjectRef{Region: "local", Bucket: "local", Key: "outputs/12.txt"}
	return &exportReceiptFixture{record: ExportRecord{Task: ExportTask{ID: 12, ProjectID: 10, CreatedBy: 11, Format: "labelplus", Status: "queued"}, Snapshot: Snapshot{Output: &output}}}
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
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	store := &exportReceiptStore{afterPut: func() error {
		repository.closed = true
		cancel()
		return context.Canceled
	}}
	service, _ := NewExportService(repository, store, AssetOptions{})
	err := service.Run(ctx, 12)
	if !errors.Is(err, context.Canceled) || !errors.Is(err, errExportConnectionClosed) || repository.record.Task.Status != "running" {
		t.Fatal("lost connection was incorrectly committed as a terminal failure", err, repository.record.Task.Status)
	}
	repository.closed, store.afterPut = false, nil
	if err := service.Run(context.Background(), 12); err != nil || repository.record.Task.Status != "succeeded" || store.puts != 1 {
		t.Fatal("queue recovery repeated PUT or failed to commit the recovered object", store.puts, err)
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
