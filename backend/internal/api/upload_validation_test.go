package api

import (
	"bytes"
	"image"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"poncis/backend/internal/biz/delivery"
	"poncis/backend/internal/biz/iam"
)

func TestUploadHTTPValidationAndTemporaryFileCleanup(t *testing.T) {
	var validImage bytes.Buffer
	if err := png.Encode(&validImage, image.NewRGBA(image.Rect(0, 0, 2, 3))); err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct {
		name, kind, message string
		body                []byte
		status              int
	}{
		{"bad_image", "image", "Supported raster image with at most 40 million pixels required", []byte("not an image"), http.StatusBadRequest},
		{"bad_text", "text", "Plain text upload required", []byte{0, 1, 2}, http.StatusBadRequest},
		{"valid_image_unconfigured_storage", "image", "Storage not configured", validImage.Bytes(), http.StatusServiceUnavailable},
	} {
		t.Run(row.name, func(t *testing.T) {
			temporary := t.TempDir()
			t.Setenv("TMPDIR", temporary)
			assets, err := delivery.NewAssetService(&deliveryRead{}, nil, delivery.AssetOptions{UploadLimit: 1024})
			if err != nil {
				t.Fatal(err)
			}
			a := &API{Dependencies: Dependencies{DeliveryAssets: assets}, Config: Config{UploadLimit: 1024}}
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
