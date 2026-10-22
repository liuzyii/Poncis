// Package delivery owns assets, frozen exports, and their storage ports.
package delivery

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"path"
	"strings"
	"time"
)

type ObjectRef struct {
	// Path is relative to the storage root selected by the process configuration.
	Path string `json:"path"`
}

// Valid requires a canonical path relative to the configured storage root.
func (r ObjectRef) Valid() bool {
	value := r.Path
	return value != "" && value != "." && value != ".." && !path.IsAbs(value) &&
		!strings.HasPrefix(value, "../") && !strings.ContainsAny(value, "\\\x00") && path.Clean(value) == value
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

// SignedObject contains an authorized read stream; the caller owns closing Body.
type SignedObject struct {
	Body         io.ReadSeekCloser
	Name         string
	DownloadName string
	ContentType  string
	ModifiedAt   time.Time
}

// SignedObjectReader is optional: remote stores serve their own signed URLs.
type SignedObjectReader interface {
	OpenSigned(context.Context, string) (SignedObject, error)
}

type ObjectStore interface {
	// Put creates an immutable object at Path and must not overwrite existing content.
	Put(context.Context, ObjectRef, io.Reader, PutMetadata) (ObjectMetadata, error)
	Open(context.Context, ObjectRef) (io.ReadCloser, error)
	Stat(context.Context, ObjectRef) (ObjectMetadata, error)
	SignRead(context.Context, ObjectRef, ReadOptions) (SignedURL, error)
	Check(context.Context) error
	Delete(context.Context, ObjectRef) error
}
