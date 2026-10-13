// Package delivery owns assets, frozen exports, and their storage ports.
package delivery

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"time"
)

type ObjectRef struct {
	// Path is relative to the storage root selected by the process configuration.
	Path string `json:"path"`
}

// NewObjectRef allocates an immutable storage path independently of database identifiers.
func NewObjectRef(prefix, extension string) ObjectRef {
	return ObjectRef{Path: prefix + rand.Text() + extension}
}

type PutMetadata struct {
	Size        int64
	ContentType string
	Checksum    string
}
type ObjectMetadata struct {
	Size        int64
	ContentType string
	Checksum    string
}
type ReadOptions struct {
	TTL time.Duration
	// Cover requests a full-page image preview. The adapter may reduce its size,
	// but must preserve the complete page and its proportions; encoding and dimensions are not fixed.
	Cover        bool
	DownloadName string
}
type SignedURL struct {
	URL       string    `json:"url"`
	ExpiresAt time.Time `json:"expires_at"`
}

var ErrObjectMissing = errors.New("object missing")

type ObjectStore interface {
	// Put creates an immutable object at Path and must not overwrite existing content.
	Put(context.Context, ObjectRef, io.Reader, PutMetadata) (ObjectMetadata, error)
	Open(context.Context, ObjectRef) (io.ReadCloser, error)
	Stat(context.Context, ObjectRef) (ObjectMetadata, error)
	SignRead(context.Context, ObjectRef, ReadOptions) (SignedURL, error)
	Check(context.Context) error
	Delete(context.Context, ObjectRef) error
}
