package api

import (
	"bytes"
	"errors"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"golang.org/x/image/bmp"
	_ "golang.org/x/image/webp"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/delivery"
	"poncis/backend/internal/biz/iam"
)

func uploadImageFixture(t *testing.T, format string) []byte {
	t.Helper()
	var body bytes.Buffer
	picture := image.NewRGBA(image.Rect(0, 0, 2, 3))
	var err error
	switch format {
	case "jpeg":
		err = jpeg.Encode(&body, picture, nil)
	case "png":
		err = png.Encode(&body, picture)
	case "gif":
		err = gif.Encode(&body, picture, nil)
	case "bmp":
		err = bmp.Encode(&body, picture)
	case "webp":
		fixture, err := os.ReadFile("../biz/delivery/testdata/upload." + format)
		if err != nil {
			t.Fatal(err)
		}
		return fixture
	}
	if err != nil {
		t.Fatal(err)
	}
	return body.Bytes()
}

func TestUploadHTTPAcceptsSupportedImageBytesForNewPagesAndReplacements(t *testing.T) {
	for _, format := range []string{"jpeg", "png", "gif", "bmp", "webp"} {
		for _, scenario := range []string{"new_page", "replacement", "oversized_attachment"} {
			t.Run(format+"/"+scenario, func(t *testing.T) {
				temporary := t.TempDir()
				t.Setenv("TMPDIR", temporary)
				body := uploadImageFixture(t, format)
				kind := "image"
				if scenario == "oversized_attachment" {
					padded := make([]byte, delivery.MaxImageUploadBytes+1)
					copy(padded, body)
					body, kind = padded, "attachment"
				}
				var requestBody bytes.Buffer
				form := multipart.NewWriter(&requestBody)
				// Neither the name nor the browser's application/octet-stream header
				// identifies these images. Only the offered bytes determine their format.
				part, err := form.CreateFormFile("file", "original.unknown")
				if err != nil {
					t.Fatal(err)
				}
				_, _ = part.Write(body)
				_ = form.WriteField("kind", kind)
				if scenario == "replacement" {
					_ = form.WriteField("exclude_file_id", "9")
				}
				_ = form.Close()
				request := httptest.NewRequest("POST", "/api/projects/5/assets", &requestBody)
				request.Header.Set("Content-Type", form.FormDataContentType())
				request.Header.Set("Idempotency-Key", "key")
				ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
				ctx.Request = request
				ctx.Params = gin.Params{{Key: "id", Value: "5"}}
				ctx.Set("actor", iam.Account{ID: 3})
				assets, _ := delivery.NewAssetService(&deliveryRead{}, nil, delivery.AssetOptions{UploadLimit: 32 * 1024 * 1024})
				a := &API{Dependencies: Dependencies{DeliveryAssets: assets}, Config: Config{UploadLimit: 32 * 1024 * 1024}}
				_, err = a.uploadAsset(ctx)
				var failure *biz.Error
				if !errors.As(err, &failure) {
					t.Fatal("upload did not report an expected validation/configuration error", err)
				}
				if scenario == "oversized_attachment" {
					if failure.Code != biz.CodeInvalid || failure.Message != "单张图片不能大于 16 MB" {
						t.Fatal("image bytes evaded the limit through attachment kind or unknown suffix", err)
					}
				} else if failure.Code != biz.CodeUnavailable || failure.Message != "Storage not configured" {
					t.Fatal("valid supported image was rejected before reaching storage", err)
				}
				left, err := os.ReadDir(temporary)
				if err != nil || len(left) != 0 {
					t.Fatal("upload left buffered files behind", left, err)
				}
			})
		}
	}
}

func TestUploadHTTPValidationAndTemporaryFileCleanup(t *testing.T) {
	var validImage bytes.Buffer
	if err := png.Encode(&validImage, image.NewRGBA(image.Rect(0, 0, 2, 3))); err != nil {
		t.Fatal(err)
	}
	imageAtLimit := make([]byte, delivery.MaxImageUploadBytes)
	copy(imageAtLimit, validImage.Bytes())
	oversizedImageAttachment := make([]byte, delivery.MaxImageUploadBytes+1)
	copy(oversizedImageAttachment, validImage.Bytes())
	for _, row := range []struct {
		name, kind, message string
		body                []byte
		status              int
		limit               int64
		excluded            string
	}{
		{"bad_image", "image", "图片格式无效或文件已损坏", []byte("not an image"), http.StatusBadRequest, 1024, ""},
		{"bad_text", "text", "Plain text upload required", []byte{0, 1, 2}, http.StatusBadRequest, 1024, ""},
		{"valid_image_unconfigured_storage", "image", "Storage not configured", validImage.Bytes(), http.StatusServiceUnavailable, 1024, ""},
		{"exactly_16_MB", "image", "Storage not configured", imageAtLimit, http.StatusServiceUnavailable, 32 * 1024 * 1024, ""},
		{"larger_than_16_MB", "image", "单张图片不能大于 16 MB", make([]byte, delivery.MaxImageUploadBytes+1), http.StatusBadRequest, 32 * 1024 * 1024, ""},
		{"image_attachment_larger_than_16_MB", "attachment", "单张图片不能大于 16 MB", oversizedImageAttachment, http.StatusBadRequest, 32 * 1024 * 1024, ""},
		{"ordinary_attachment_larger_than_16_MB", "attachment", "Storage not configured", make([]byte, delivery.MaxImageUploadBytes+1), http.StatusServiceUnavailable, 32 * 1024 * 1024, ""},
		{"valid_excluded_page", "image", "Storage not configured", validImage.Bytes(), http.StatusServiceUnavailable, 1024, "9"},
		{"invalid_excluded_page", "image", "exclude_file_id 必须是有效的文件 ID", validImage.Bytes(), http.StatusBadRequest, 1024, "not-an-id"},
		{"zero_excluded_page", "image", "exclude_file_id 必须是有效的文件 ID", validImage.Bytes(), http.StatusBadRequest, 1024, "0"},
		{"noncanonical_excluded_page", "image", "exclude_file_id 必须是有效的文件 ID", validImage.Bytes(), http.StatusBadRequest, 1024, "09"},
	} {
		t.Run(row.name, func(t *testing.T) {
			temporary := t.TempDir()
			t.Setenv("TMPDIR", temporary)
			assets, err := delivery.NewAssetService(&deliveryRead{}, nil, delivery.AssetOptions{UploadLimit: row.limit})
			if err != nil {
				t.Fatal(err)
			}
			a := &API{Dependencies: Dependencies{DeliveryAssets: assets}, Config: Config{UploadLimit: row.limit}}
			gin.SetMode(gin.ReleaseMode)
			router := gin.New()
			router.POST("/api/projects/:id/assets", func(c *gin.Context) {
				c.Set("actor", iam.Account{ID: 3})
			}, a.respond(201, a.uploadAsset))
			var requestBody bytes.Buffer
			form := multipart.NewWriter(&requestBody)
			part, err := form.CreateFormFile("file", "content")
			if err != nil {
				t.Fatal(err)
			}
			if _, err = part.Write(row.body); err != nil {
				t.Fatal(err)
			}
			if err = form.WriteField("kind", row.kind); err != nil {
				t.Fatal(err)
			}
			if row.excluded != "" {
				if err = form.WriteField("exclude_file_id", row.excluded); err != nil {
					t.Fatal(err)
				}
			}
			if err = form.Close(); err != nil {
				t.Fatal(err)
			}
			request := httptest.NewRequest("POST", "/api/projects/5/assets", &requestBody)
			request.Header.Set("Content-Type", form.FormDataContentType())
			request.Header.Set("Idempotency-Key", "key")
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			if response.Code != row.status || !strings.Contains(response.Body.String(), row.message) {
				t.Fatal("upload validation contract changed", response.Code, response.Body.String())
			}
			left, err := os.ReadDir(temporary)
			if err != nil || len(left) != 0 {
				t.Fatal("upload left buffered files behind", left, err)
			}
		})
	}
}
