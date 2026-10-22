package delivery

import (
	"context"
	"io"

	"poncis/backend/internal/biz"
)

// Each supported format owns the complete artifact contract. Execution never
// guesses a builder or extension from an unvalidated request string.
type exportFormat struct {
	extension, contentType string
	imagesOnly, originals  bool
	write                  func(*ExportService, context.Context, Snapshot, io.Writer) error
}

var exportFormats = map[string]exportFormat{
	"labelplus": {extension: ".txt", contentType: "text/plain; charset=utf-8", imagesOnly: true,
		write: func(_ *ExportService, _ context.Context, snapshot Snapshot, dst io.Writer) error {
			return WriteLabelplus(dst, snapshot)
		}},
	"zip": {extension: ".zip", contentType: "application/zip", originals: true, write: (*ExportService).writeZIP},
}

func exportFormatNamed(name string) (exportFormat, error) {
	format, exists := exportFormats[name]
	if !exists {
		return exportFormat{}, &biz.Error{Code: biz.CodeInvalid, Message: "导出格式无效，请选择 zip 或 txt（LabelPlus）。"}
	}
	return format, nil
}
