package delivery

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"strings"
	"testing"
	"time"

	"poncis/backend/internal/biz"
)

type uploadAdmissionRepository struct {
	AssetRepository
	AssetWriter
	transactions int
	accepted     UploadInput
	content      []byte
}

var admittedUpload = errors.New("upload reached asset creation")

func (r *uploadAdmissionRepository) WithinAssets(ctx context.Context, _ int64, run func(AssetWriter) error) error {
	r.transactions++
	return run(r)
}
func (r *uploadAdmissionRepository) FindUpload(context.Context, int64, string) (Asset, bool, error) {
	return Asset{}, false, nil
}
func (r *uploadAdmissionRepository) CreateUpload(_ context.Context, in UploadInput, _, _ string, _ AssetOptions) (Asset, error) {
	r.accepted = in
	r.content, _ = io.ReadAll(in.Body)
	return Asset{}, admittedUpload
}

func rasterUpload(t *testing.T, format string) []byte {
	t.Helper()
	var body bytes.Buffer
	picture := image.NewRGBA(image.Rect(0, 0, 2, 3))
	var err error
	switch format {
	case "png":
		err = png.Encode(&body, picture)
	case "jpeg":
		err = jpeg.Encode(&body, picture, nil)
	case "gif":
		err = gif.Encode(&body, picture, nil)
	default:
		t.Fatalf("unsupported fixture format %s", format)
	}
	if err != nil {
		t.Fatal(err)
	}
	return body.Bytes()
}

func TestUploadContentValidationPrecedesAssetReservation(t *testing.T) {
	oversize := rasterUpload(t, "gif")
	binary.LittleEndian.PutUint16(oversize[6:8], 7000)
	binary.LittleEndian.PutUint16(oversize[8:10], 7000)
	for _, row := range []struct {
		name, kind, contentType, message string
		body                             []byte
	}{
		{"invalid_raster", "image", "image/png", "Supported raster image with at most 40 million pixels required", []byte("not an image")},
		{"unsupported_svg", "image", "image/svg+xml", "Supported raster image with at most 40 million pixels required", []byte("<svg></svg>")},
		{"oversize_raster", "image", "image/gif", "Supported raster image with at most 40 million pixels required", oversize},
		{"non_plain_text", "text", "application/octet-stream", "Plain text upload required", []byte{0, 1, 2}},
	} {
		t.Run(row.name, func(t *testing.T) {
			for _, configured := range []bool{false, true} {
				repository := &uploadAdmissionRepository{}
				var store AssetStore
				if configured {
					store = interruptedUploadStore{}
				}
				service, err := NewAssetService(repository, store, AssetOptions{UploadLimit: 1024})
				if err != nil {
					t.Fatal(err)
				}
				_, err = service.Upload(context.Background(), biz.Actor{ID: 3}, UploadInput{
					ProjectID: 5, Name: "../invalid-name", Kind: row.kind, ContentType: row.contentType,
					RequestKey: "key", Size: int64(len(row.body)), Body: bytes.NewReader(row.body),
				})
				var failure *biz.Error
				if !errors.As(err, &failure) || failure.Code != biz.CodeInvalid || failure.Message != row.message || repository.transactions != 0 {
					t.Fatal("content validation order or reservation changed", configured, repository.transactions, err)
				}
			}
		})
	}
}

func TestUploadDerivesRasterDimensionsAndRewindsAcceptedContent(t *testing.T) {
	for _, format := range []string{"png", "jpeg", "gif"} {
		t.Run(format, func(t *testing.T) {
			body := rasterUpload(t, format)
			reader := bytes.NewReader(body)
			_, _ = reader.Seek(0, io.SeekEnd)
			repository := &uploadAdmissionRepository{}
			service, err := NewAssetService(repository, interruptedUploadStore{}, AssetOptions{UploadLimit: 1024})
			if err != nil {
				t.Fatal(err)
			}
			_, err = service.Upload(context.Background(), biz.Actor{ID: 3}, UploadInput{
				ProjectID: 5, Name: "page." + format, Kind: "image", RequestKey: "key", Size: int64(len(body)),
				Width: new(999), Height: new(999), Body: reader,
			})
			if !errors.Is(err, admittedUpload) || repository.transactions != 1 || repository.accepted.Name != "page."+format || repository.accepted.DisplayName != "page" || repository.accepted.Width == nil || *repository.accepted.Width != 2 || repository.accepted.Height == nil || *repository.accepted.Height != 3 || !bytes.Equal(repository.content, body) {
				t.Fatal("accepted bytes or real image dimensions changed", repository.accepted, err)
			}
		})
	}
	for _, kind := range []string{"text", "attachment"} {
		t.Run(kind, func(t *testing.T) {
			body := []byte("plain content")
			reader := bytes.NewReader(body)
			_, _ = reader.Seek(0, io.SeekEnd)
			repository := &uploadAdmissionRepository{}
			service, err := NewAssetService(repository, interruptedUploadStore{}, AssetOptions{UploadLimit: 1024})
			if err != nil {
				t.Fatal(err)
			}
			_, err = service.Upload(context.Background(), biz.Actor{ID: 3}, UploadInput{
				ProjectID: 5, Name: "content", Kind: kind, RequestKey: "key", Size: int64(len(body)),
				ContentType: "text/plain; charset=utf-8", Body: reader,
			})
			if !errors.Is(err, admittedUpload) || !bytes.Equal(repository.content, body) {
				t.Fatal("accepted content was not rewound", err)
			}
		})
	}
}

type uploadReceiptRepository struct {
	AssetRepository
	AssetWriter
	failed func(context.Context, int64) error
}

type readyUploadRepository struct {
	AssetRepository
	AssetWriter
	value Asset
}

func (r *readyUploadRepository) WithinAssets(ctx context.Context, _ int64, run func(AssetWriter) error) error {
	return run(r)
}
func (r *readyUploadRepository) FindUpload(context.Context, int64, string) (Asset, bool, error) {
	return r.value, true, nil
}

func TestUploadRetryUsesPhysicalNameAndPreservesDisplayName(t *testing.T) {
	checksum := "content-checksum"
	repository := &readyUploadRepository{value: Asset{ID: 7, Name: "source.txt", DisplayName: "人工修改名称", Purpose: "source_text", Status: "ready", Checksum: &checksum}}
	service, err := NewAssetService(repository, interruptedUploadStore{}, AssetOptions{UploadLimit: 1024})
	if err != nil {
		t.Fatal(err)
	}
	input := UploadInput{ProjectID: 5, Name: "source.txt", Kind: "text", ContentType: "text/plain", RequestKey: "same-key", Checksum: checksum, Size: 1, Body: strings.NewReader("x")}
	value, err := service.Upload(context.Background(), biz.Actor{ID: 3}, input)
	if err != nil || value.Name != "source.txt" || value.DisplayName != "人工修改名称" {
		t.Fatal("edited display name broke upload idempotency", value, err)
	}
	input.Name = "different.txt"
	_, err = service.Upload(context.Background(), biz.Actor{ID: 3}, input)
	var failure *biz.Error
	if !errors.As(err, &failure) || failure.Code != biz.CodeConflict {
		t.Fatal("changed physical name reused an existing upload key", err)
	}
}

func (r *uploadReceiptRepository) WithinAssets(ctx context.Context, _ int64, run func(AssetWriter) error) error {
	return run(r)
}
func (r *uploadReceiptRepository) FindUpload(context.Context, int64, string) (Asset, bool, error) {
	return Asset{}, false, nil
}
func (r *uploadReceiptRepository) CreateUpload(context.Context, UploadInput, string, string, AssetOptions) (Asset, error) {
	return Asset{ID: 7, Status: "pending"}, nil
}
func (r *uploadReceiptRepository) MarkUploadFailed(ctx context.Context, id int64) error {
	return r.failed(ctx, id)
}

type interruptedUploadStore struct {
	AssetStore
	cancel context.CancelFunc
}

func (s interruptedUploadStore) Stat(context.Context, ObjectRef) (ObjectMetadata, error) {
	return ObjectMetadata{}, ErrObjectMissing
}
func (s interruptedUploadStore) Put(context.Context, ObjectRef, io.Reader, PutMetadata) (ObjectMetadata, error) {
	s.cancel()
	return ObjectMetadata{}, context.Canceled
}

func TestInterruptedUploadPersistsFailureAndPreservesReceiptErrors(t *testing.T) {
	for _, receiptFails := range []bool{false, true} {
		name := "receipt_succeeds"
		if receiptFails {
			name = "receipt_fails"
		}
		t.Run(name, func(t *testing.T) {
			type attributionKey struct{}
			ctx, cancel := context.WithCancel(context.WithValue(context.Background(), attributionKey{}, "upload"))
			defer cancel()
			receiptErr := errors.New("synthetic receipt failure")
			calls := 0
			repository := &uploadReceiptRepository{failed: func(receipt context.Context, id int64) error {
				calls++
				if receipt.Err() != nil || receipt.Value(attributionKey{}) != "upload" || id != 7 {
					t.Fatal("cancelled upload lost its failure receipt", receipt.Err(), id)
				}
				deadline, ok := receipt.Deadline()
				if !ok || deadline.After(time.Now().Add(5*time.Second)) {
					t.Fatal("upload receipt is not bounded")
				}
				if receiptFails {
					return receiptErr
				}
				return nil
			}}
			service, err := NewAssetService(repository, interruptedUploadStore{cancel: cancel}, AssetOptions{UploadLimit: 1024})
			if err != nil {
				t.Fatal(err)
			}
			_, err = service.Upload(ctx, biz.Actor{ID: 3}, UploadInput{
				ProjectID: 5, Name: "source.txt", Kind: "text", ContentType: "text/plain; charset=utf-8", RequestKey: "synthetic-key", Size: 1, Body: strings.NewReader("x"),
			})
			var failure *biz.Error
			if calls != 1 || !errors.As(err, &failure) || failure.Code != biz.CodeUnavailable || !errors.Is(err, context.Canceled) {
				t.Fatal("interrupted upload was not reported correctly", calls, err)
			}
			if errors.Is(err, receiptErr) != receiptFails {
				t.Fatal("receipt failure was hidden", err)
			}
		})
	}
}

type lateUploadRepository struct {
	AssetRepository
	AssetWriter
	completed             Asset
	stores, notifications int
}

func (r *lateUploadRepository) WithinAssets(ctx context.Context, _ int64, run func(AssetWriter) error) error {
	return run(r)
}
func (r *lateUploadRepository) FindUpload(context.Context, int64, string) (Asset, bool, error) {
	return Asset{}, false, nil
}
func (r *lateUploadRepository) CreateUpload(context.Context, UploadInput, string, string, AssetOptions) (Asset, error) {
	return Asset{ID: 7, Status: "pending", Location: ObjectRef{Bucket: "synthetic", Key: "upload.txt"}}, nil
}
func (r *lateUploadRepository) LockAsset(context.Context, int64) (Asset, error) {
	return r.completed, nil
}
func (r *lateUploadRepository) StoreAsset(_ context.Context, value Asset) (Asset, error) {
	r.stores++
	return value, nil
}
func (r *lateUploadRepository) Notify(context.Context, int64, int64, string) error {
	r.notifications++
	return nil
}

type lateUploadStore struct{ AssetStore }

func (lateUploadStore) Stat(context.Context, ObjectRef) (ObjectMetadata, error) {
	return ObjectMetadata{Size: 1, Checksum: "same-content", VersionID: new("later-upload")}, nil
}

func TestLateUploadCompletionKeepsTheFirstPublishedVersion(t *testing.T) {
	for _, status := range []string{"ready", "archived"} {
		t.Run(status, func(t *testing.T) {
			repository := &lateUploadRepository{completed: Asset{ID: 7, Status: status, AccessState: "blocked",
				Location: ObjectRef{Bucket: "synthetic", Key: "upload.txt", VersionID: new("already-published")}}}
			service, err := NewAssetService(repository, lateUploadStore{}, AssetOptions{UploadLimit: 1024})
			if err != nil {
				t.Fatal(err)
			}
			value, err := service.Upload(context.Background(), biz.Actor{ID: 3}, UploadInput{
				ProjectID: 5, Name: "source.txt", Kind: "text", RequestKey: "synthetic-key", Size: 1,
				ContentType: "text/plain", Checksum: "same-content", Body: strings.NewReader("x"),
			})
			if status == "ready" {
				if err != nil || value.Status != "ready" || value.AccessState != "blocked" || value.Location.VersionID == nil || *value.Location.VersionID != "already-published" {
					t.Fatal("late completion replaced the already-published asset state", value, err)
				}
			} else {
				var failure *biz.Error
				if !errors.As(err, &failure) || failure.Code != biz.CodeConflict || failure.Message != "Asset is archived" {
					t.Fatal("late completion revived an archived asset", value, err)
				}
			}
			if repository.stores != 0 || repository.notifications != 0 {
				t.Fatal("late upload completion rewrote or notified a terminal asset", repository.stores, repository.notifications)
			}
		})
	}
}
