// Package delivery owns assets, frozen exports, and their storage ports.
package delivery

import (
	"context"
	"errors"
	"io"
	"time"
)

type ObjectRef struct {
	Region    string  `json:"region"`
	Bucket    string  `json:"bucket"`
	Key       string  `json:"key"`
	VersionID *string `json:"version_id,omitempty"`
}
type PutMetadata struct {
	Size        int64
	ContentType string
	Checksum    string
	// Export tasks require physical key uniqueness, including after an uncertain upload response.
	RequireUnversioned bool
}
type ObjectMetadata struct {
	Size        int64
	ContentType string
	VersionID   *string
	Checksum    string
}
type ReadOptions struct {
	TTL          time.Duration
	Style        string
	DownloadName string
}
type SignedURL struct {
	URL       string    `json:"url"`
	ExpiresAt time.Time `json:"expires_at"`
}

var ErrObjectMissing = errors.New("object missing")

type ObjectStore interface {
	Put(context.Context, ObjectRef, io.Reader, PutMetadata) (ObjectMetadata, error)
	Open(context.Context, ObjectRef) (io.ReadCloser, error)
	Stat(context.Context, ObjectRef) (ObjectMetadata, error)
	SignRead(context.Context, ObjectRef, ReadOptions) (SignedURL, error)
	Check(context.Context) error
	Delete(context.Context, ObjectRef) error
}
