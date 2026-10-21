package storage

import (
	"errors"
	"os"

	"poncis/backend/internal/biz/delivery"
)

// NewExportBuffer creates disk-backed scratch space for an artifact. The supported
// WSL and container runtimes allow unlinking an open file: its bytes stay readable,
// and the kernel reclaims them after Close or process exit without a leftover ZIP.
func NewExportBuffer() (delivery.ArtifactBuffer, error) {
	file, err := os.CreateTemp("", "poncis-export-*")
	if err != nil {
		return nil, err
	}
	if err := os.Remove(file.Name()); err != nil {
		return nil, errors.Join(err, file.Close(), os.Remove(file.Name()))
	}
	return file, nil
}
