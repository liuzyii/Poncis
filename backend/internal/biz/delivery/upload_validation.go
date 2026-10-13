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

const invalidImageMessage = "图片格式无效或文件已损坏，请上传 JPG、JPEG、PNG、GIF、WebP 或 BMP 图片。"

// inspectUpload validates source content and derives image dimensions from the offered bytes.
// HTTP supplies its sniffed content type and buffered body; all callers share these content rules.
func inspectUpload(in *UploadInput) error {
	if in.Body == nil {
		return &biz.Error{Code: biz.CodeInvalid, Message: "file is required"}
	}
	// HTTP sniffs this type from the actual bytes. An image cannot evade its intake limit
	// by being submitted as an attachment; ordinary attachments keep their separate limit.
	if in.Size > MaxImageUploadBytes && (in.Kind == "image" || strings.HasPrefix(in.ContentType, "image/")) {
		return &biz.Error{Code: biz.CodeInvalid, Message: "单张图片不能大于 16 MB"}
	}
	if in.Kind == "image" {
		if _, err := in.Body.Seek(0, io.SeekStart); err != nil {
			return err
		}
		dimensions, format, err := image.DecodeConfig(in.Body)
		if err != nil {
			return &biz.Error{Code: biz.CodeInvalid, Message: invalidImageMessage}
		}
		switch format {
		case "jpeg", "png", "gif", "webp", "bmp":
		default:
			return &biz.Error{Code: biz.CodeInvalid, Message: invalidImageMessage}
		}
		if dimensions.Width < 1 || dimensions.Height < 1 {
			return &biz.Error{Code: biz.CodeInvalid, Message: "图片尺寸无效，请选择宽高大于 0 的图片。"}
		}
		if int64(dimensions.Width) > 40000000/int64(dimensions.Height) {
			return &biz.Error{Code: biz.CodeInvalid, Message: "图片像素总数不能超过 4000 万，请缩小图片后上传。"}
		}
		in.ContentType = "image/" + format
		in.Width = &dimensions.Width
		in.Height = &dimensions.Height
	} else if in.Kind == "text" && !strings.HasPrefix(in.ContentType, "text/plain") {
		return &biz.Error{Code: biz.CodeInvalid, Message: "Plain text upload required"}
	}
	_, err := in.Body.Seek(0, io.SeekStart)
	return err
}
