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
	"os"
	"strings"
	"testing"
	"time"

	"golang.org/x/image/bmp"
	_ "golang.org/x/image/webp"

	"poncis/backend/internal/biz"
)

type accessAssetRepository struct {
	AssetRepository
	value Asset
}

func (r accessAssetRepository) Asset(context.Context, int64) (Asset, error) {
	return r.value, nil
}

type accessAssetStore struct {
	AssetStore
	options ReadOptions
	ref     ObjectRef
	calls   int
}

func (s *accessAssetStore) SignRead(_ context.Context, ref ObjectRef, options ReadOptions) (SignedURL, error) {
	s.calls++
	s.ref, s.options = ref, options
	return SignedURL{URL: "https://storage.example.test/read"}, nil
}

func TestAssetAccessExpressesPreviewAndDownloadWithoutStorageRules(t *testing.T) {
	for _, row := range []struct {
		purpose, variant string
		cover            bool
		download         string
		invalid          bool
	}{
		{"source_image", "", false, "", false},
		{"source_image", "original", false, "", false},
		{"source_image", "cover", true, "", false},
		{"source_image", "download", false, "原稿.jpg", false},
		{"export", "original", false, "原稿.jpg", false},
		{"source_text", "cover", false, "", true},
	} {
		t.Run(row.purpose+"/"+row.variant, func(t *testing.T) {
			asset := Asset{ID: 7, Purpose: row.purpose, Name: "原稿.jpg", Location: ObjectRef{Path: "files/immutable.jpg"}, Status: "ready", AccessState: "open"}
			store := &accessAssetStore{}
			service, err := NewAssetService(accessAssetRepository{value: asset}, store, AssetOptions{URLTTL: time.Minute})
			if err != nil {
				t.Fatal(err)
			}
			_, err = service.Access(context.Background(), asset.ID, row.variant)
			if row.invalid {
				var failure *biz.Error
				if !errors.As(err, &failure) || failure.Code != biz.CodeInvalid || store.calls != 0 {
					t.Fatal("non-image cover reached storage", err, store.calls)
				}
				return
			}
			if err != nil || store.calls != 1 || store.ref != asset.Location || store.options.TTL != time.Minute || store.options.Cover != row.cover || store.options.DownloadName != row.download {
				t.Fatal("asset read lost its neutral preview or download intent", store.options, err)
			}
		})
	}
}

type uploadAdmissionRepository struct {
	AssetRepository
	AssetWriter
	transactions int
	admissions   int
	admissionErr error
	admission    UploadAdmission
	excludedPage *int64
	accepted     Asset
}

var admittedUpload = errors.New("upload reached asset creation")

func (r *uploadAdmissionRepository) WithinAssets(ctx context.Context, _ int64, run func(AssetWriter) error) error {
	r.transactions++
	return run(r)
}
func (r *uploadAdmissionRepository) FindUpload(context.Context, int64, string) (Asset, bool, error) {
	return Asset{}, false, nil
}
func (r *uploadAdmissionRepository) UploadAdmission(_ context.Context, _ int64, excluded *int64, _ string) (UploadAdmission, error) {
	r.admissions++
	r.excludedPage = excluded
	return r.admission, r.admissionErr
}
func (r *uploadAdmissionRepository) CreateUpload(_ context.Context, value Asset) (Asset, error) {
	r.accepted = value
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
	case "bmp":
		err = bmp.Encode(&body, picture)
	case "webp":
		// Real lossless WebP fixture from x/image v0.46.0.
		// The fixture exercises its actual bitstream.
		fixture, err := os.ReadFile("testdata/upload." + format)
		if err != nil {
			t.Fatal(err)
		}
		return fixture
	default:
		t.Fatalf("unsupported fixture format %s", format)
	}
	if err != nil {
		t.Fatal(err)
	}
	return body.Bytes()
}

func TestReplacementImageUsesContentInsteadOfFileSuffixAndOfferedMIME(t *testing.T) {
	for _, format := range []string{"bmp", "webp"} {
		t.Run(format, func(t *testing.T) {
			body := rasterUpload(t, format)
			reader := bytes.NewReader(body)
			repository := &uploadAdmissionRepository{admission: UploadAdmission{PageKind: "image", PageCount: 256}}
			service, _ := NewAssetService(repository, interruptedUploadStore{}, AssetOptions{UploadLimit: 32 * 1024 * 1024})
			_, err := service.Upload(context.Background(), biz.Actor{ID: 3}, UploadInput{
				ProjectID: 5, ExcludePageID: new(int64(9)), Name: "original.jpeg", Kind: "image", ContentType: "image/jpeg",
				RequestKey: "key", Size: int64(len(body)), Body: reader,
			})
			remaining, readErr := io.ReadAll(reader)
			if !errors.Is(err, admittedUpload) || repository.accepted.Name != "original.jpeg" || repository.accepted.ContentType == nil || *repository.accepted.ContentType != "image/"+format || readErr != nil || !bytes.Equal(remaining, body) {
				t.Fatal("replacement trusted suffix/MIME or rewrote the source", repository.accepted, err)
			}
		})
	}
}

func TestUploadContentValidationPrecedesAssetReservation(t *testing.T) {
	oversize := rasterUpload(t, "gif")
	binary.LittleEndian.PutUint16(oversize[6:8], 7000)
	binary.LittleEndian.PutUint16(oversize[8:10], 7000)
	for _, row := range []struct {
		name, kind, contentType, message string
		body                             []byte
	}{
		{"invalid_raster", "image", "image/png", invalidImageMessage, []byte("not an image")},
		{"unsupported_svg", "image", "image/svg+xml", invalidImageMessage, []byte("<svg></svg>")},
		{"oversize_raster", "image", "image/gif", "图片像素总数不能超过 4000 万，请缩小图片后上传。", oversize},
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

func TestImageUploadLimitAllowsExactly16MBAndRejectsLargerBeforeDecoding(t *testing.T) {
	body := make([]byte, MaxImageUploadBytes)
	copy(body, rasterUpload(t, "png"))
	for _, size := range []int64{MaxImageUploadBytes, MaxImageUploadBytes + 1} {
		repository := &uploadAdmissionRepository{}
		service, err := NewAssetService(repository, interruptedUploadStore{}, AssetOptions{UploadLimit: 32 * 1024 * 1024})
		if err != nil {
			t.Fatal(err)
		}
		content := body
		if size > MaxImageUploadBytes {
			// The size rule must answer before even malformed image content is decoded.
			content = []byte("not an image")
		}
		_, err = service.Upload(context.Background(), biz.Actor{ID: 3}, UploadInput{
			ProjectID: 5, Name: "page.png", Kind: "image", RequestKey: "key", Size: size, Body: bytes.NewReader(content),
		})
		if size == MaxImageUploadBytes {
			if !errors.Is(err, admittedUpload) || repository.admissions != 1 || repository.accepted.SizeBytes == nil || *repository.accepted.SizeBytes != MaxImageUploadBytes {
				t.Fatal("image at the limit was rejected", err, repository.admissions)
			}
		} else {
			var failure *biz.Error
			if !errors.As(err, &failure) || failure.Code != biz.CodeInvalid || failure.Message != "单张图片不能大于 16 MB" || repository.transactions != 0 {
				t.Fatal("oversized image entered upload admission", err, repository.transactions)
			}
		}
	}
	for _, kind := range []string{"text"} {
		if _, err := validateUpload(UploadInput{Name: "content.txt", Kind: kind, RequestKey: "key", Size: MaxImageUploadBytes + 1}, 32*1024*1024); err != nil {
			t.Fatal("image-specific limit changed other asset kinds", kind, err)
		}
	}
}

func TestUploadAdmissionRejectsBeforeCreatingAnAssetAndReceivesExcludedPage(t *testing.T) {
	for _, admission := range []UploadAdmission{{PageKind: "text", NameTaken: true}, {PageKind: "text", ProjectArchived: true}} {
		repository := &uploadAdmissionRepository{admission: admission}
		service, _ := NewAssetService(repository, interruptedUploadStore{}, AssetOptions{UploadLimit: 1024})
		_, err := service.Upload(context.Background(), biz.Actor{ID: 3}, UploadInput{
			ProjectID: 5, ExcludePageID: new(int64(9)), Name: "page.txt", Kind: "text", ContentType: "text/plain",
			RequestKey: "key", Size: 1, Body: strings.NewReader("x"),
		})
		var failure *biz.Error
		if !errors.As(err, &failure) || failure.Code != biz.CodeConflict || repository.transactions != 1 || repository.admissions != 1 || repository.accepted.ProjectID != 0 || repository.excludedPage == nil || *repository.excludedPage != 9 {
			t.Fatal("upload admission failed after reserving an asset or lost its page", err, repository)
		}
	}
}

func TestUploadAdmissionUsesPageCountOnlyForNewTranslatablePages(t *testing.T) {
	for _, row := range []struct {
		name      string
		kind      string
		excluded  *int64
		admission UploadAdmission
		code      biz.Code
	}{
		{"last image page", "image", nil, UploadAdmission{PageCount: 255}, ""},
		{"image page limit", "image", nil, UploadAdmission{PageCount: 256}, biz.CodeConflict},
		{"text page limit", "text", nil, UploadAdmission{PageCount: 256}, biz.CodeConflict},
		{"replacement at limit", "image", new(int64(9)), UploadAdmission{PageKind: "image", PageCount: 256}, ""},
		{"different page kind", "image", new(int64(9)), UploadAdmission{PageKind: "text"}, biz.CodeInvalid},
	} {
		t.Run(row.name, func(t *testing.T) {
			err := validateUploadAdmission(UploadInput{Kind: row.kind, ExcludePageID: row.excluded}, row.admission)
			if row.code == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			var failure *biz.Error
			if !errors.As(err, &failure) || failure.Code != row.code {
				t.Fatal("upload admission accepted an invalid new page", err)
			}
		})
	}
}

func TestUploadChecksRasterDimensionsLocallyAndRewindsAcceptedContent(t *testing.T) {
	for _, format := range []string{"png", "jpeg", "gif", "bmp", "webp"} {
		t.Run(format, func(t *testing.T) {
			body := rasterUpload(t, format)
			reader := bytes.NewReader(body)
			_, _ = reader.Seek(0, io.SeekEnd)
			repository := &uploadAdmissionRepository{}
			service, err := NewAssetService(repository, interruptedUploadStore{}, AssetOptions{UploadLimit: 32 * 1024 * 1024})
			if err != nil {
				t.Fatal(err)
			}
			_, err = service.Upload(context.Background(), biz.Actor{ID: 3}, UploadInput{
				ProjectID: 5, Name: "page." + format, Kind: "image", RequestKey: "key", Size: int64(len(body)),
				Body: reader,
			})
			remaining, readErr := io.ReadAll(reader)
			if !errors.Is(err, admittedUpload) || repository.transactions != 1 || repository.accepted.Name != "page."+format || repository.accepted.ContentType == nil || *repository.accepted.ContentType != "image/"+format || readErr != nil || !bytes.Equal(remaining, body) {
				t.Fatal("accepted bytes or real image content changed", repository.accepted, err)
			}
			value := repository.accepted
			if value.ID != 0 || value.ProjectID != 5 || value.Purpose != "source_image" || value.Status != "pending" || value.AccessState != "open" || !value.Location.Valid() || !strings.HasSuffix(value.Location.Path, "."+format) || value.SizeBytes == nil || *value.SizeBytes != int64(len(body)) || value.Checksum == nil || value.OperationKey == nil || *value.OperationKey != "3:key" {
				t.Fatal("upload command did not prepare the stored asset", value)
			}
		})
	}
	for _, row := range []struct{ name, suffix string }{{"content", ""}, {"content.TXT", ".txt"}, {"content.extensiontoolong", ""}} {
		t.Run(row.name, func(t *testing.T) {
			body := []byte("plain content")
			reader := bytes.NewReader(body)
			_, _ = reader.Seek(0, io.SeekEnd)
			repository := &uploadAdmissionRepository{}
			service, err := NewAssetService(repository, interruptedUploadStore{}, AssetOptions{UploadLimit: 1024})
			if err != nil {
				t.Fatal(err)
			}
			_, err = service.Upload(context.Background(), biz.Actor{ID: 3}, UploadInput{
				ProjectID: 5, Name: row.name, Kind: "text", RequestKey: "key", Size: int64(len(body)),
				ContentType: "text/plain; charset=utf-8", Body: reader,
			})
			remaining, readErr := io.ReadAll(reader)
			if !errors.Is(err, admittedUpload) || readErr != nil || !bytes.Equal(remaining, body) {
				t.Fatal("accepted content was not rewound", err)
			}
			value := repository.accepted
			if value.Purpose != "source_text" || strings.Contains(value.Location.Path, ".") != (row.suffix != "") || !strings.HasSuffix(value.Location.Path, row.suffix) {
				t.Fatal("text asset lost its purpose or normalized suffix", value)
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

func TestUploadRetryUsesPhysicalName(t *testing.T) {
	checksum := "content-checksum"
	repository := &readyUploadRepository{value: Asset{ID: 7, Name: "source.txt", Purpose: "source_text", Status: "ready", Checksum: &checksum}}
	service, err := NewAssetService(repository, interruptedUploadStore{}, AssetOptions{UploadLimit: 1024})
	if err != nil {
		t.Fatal(err)
	}
	input := UploadInput{ProjectID: 5, Name: "source.txt", Kind: "text", ContentType: "text/plain", RequestKey: "same-key", Checksum: checksum, Size: 1, Body: strings.NewReader("x")}
	value, err := service.Upload(context.Background(), biz.Actor{ID: 3}, input)
	if err != nil || value.Name != "source.txt" {
		t.Fatal("physical name broke upload idempotency", value, err)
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
func (r *uploadReceiptRepository) UploadAdmission(context.Context, int64, *int64, string) (UploadAdmission, error) {
	return UploadAdmission{}, nil
}
func (r *uploadReceiptRepository) CreateUpload(_ context.Context, value Asset) (Asset, error) {
	value.ID = 7
	return value, nil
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
func (r *lateUploadRepository) UploadAdmission(context.Context, int64, *int64, string) (UploadAdmission, error) {
	return UploadAdmission{}, nil
}
func (r *lateUploadRepository) CreateUpload(_ context.Context, value Asset) (Asset, error) {
	value.ID = 7
	return value, nil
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
	return ObjectMetadata{Size: 1, Checksum: "same-content"}, nil
}

func TestLateUploadCompletionKeepsTheFirstPublishedState(t *testing.T) {
	for _, status := range []string{"ready", "archived"} {
		t.Run(status, func(t *testing.T) {
			repository := &lateUploadRepository{completed: Asset{ID: 7, Status: status, AccessState: "blocked",
				Location: ObjectRef{Path: "upload.txt"}, Checksum: new("already-published")}}
			service, err := NewAssetService(repository, lateUploadStore{}, AssetOptions{UploadLimit: 1024})
			if err != nil {
				t.Fatal(err)
			}
			value, err := service.Upload(context.Background(), biz.Actor{ID: 3}, UploadInput{
				ProjectID: 5, Name: "source.txt", Kind: "text", RequestKey: "synthetic-key", Size: 1,
				ContentType: "text/plain", Checksum: "same-content", Body: strings.NewReader("x"),
			})
			if status == "ready" {
				if err != nil || value.Status != "ready" || value.AccessState != "blocked" || value.Location != repository.completed.Location || value.Checksum == nil || *value.Checksum != "already-published" {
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
