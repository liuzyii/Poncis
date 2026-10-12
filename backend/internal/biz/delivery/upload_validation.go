package delivery

import (
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"strings"

	"poncis/backend/internal/biz"
)

// inspectUpload validates source content and derives image dimensions from the offered bytes.
// HTTP supplies its sniffed content type and buffered body; all callers share these content rules.
func inspectUpload(in *UploadInput) error {
	if in.Body == nil {
		return &biz.Error{Code: biz.CodeInvalid, Message: "file is required"}
	}
	if in.Kind == "image" {
		if _, err := in.Body.Seek(0, io.SeekStart); err != nil {
			return err
		}
		dimensions, _, err := image.DecodeConfig(in.Body)
		if err != nil || dimensions.Width < 1 || dimensions.Height < 1 || int64(dimensions.Width)*int64(dimensions.Height) > 40000000 {
			return &biz.Error{Code: biz.CodeInvalid, Message: "Supported raster image with at most 40 million pixels required"}
		}
		in.Width = &dimensions.Width
		in.Height = &dimensions.Height
	} else if in.Kind == "text" && !strings.HasPrefix(in.ContentType, "text/plain") {
		return &biz.Error{Code: biz.CodeInvalid, Message: "Plain text upload required"}
	}
	_, err := in.Body.Seek(0, io.SeekStart)
	return err
}
