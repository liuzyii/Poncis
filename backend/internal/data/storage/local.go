package storage

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/delivery"
)

type LocalStore struct {
	directory string
	readURL   string
	secret    string
}

// NewLocal validates the local transport settings and prepares the directory it will serve from.
func NewLocal(cfg Config) (*LocalStore, error) {
	if !filepath.IsAbs(cfg.LocalStorageDir) || len(cfg.SessionSecret) < 32 {
		return nil, &biz.Error{Code: biz.CodeInvalid, Message: "Local storage requires an absolute directory and SESSION_SECRET of at least 32 bytes"}
	}
	u, err := url.Parse(cfg.LocalReadURL)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return nil, &biz.Error{Code: biz.CodeInvalid, Message: "Local storage requires an HTTP(S) read endpoint without credentials, query or fragment"}
	}
	if err = os.MkdirAll(cfg.LocalStorageDir, 0750); err != nil {
		return nil, err
	}
	return &LocalStore{directory: cfg.LocalStorageDir, readURL: u.String(), secret: cfg.SessionSecret}, nil
}

// localPath accepts only a clean relative path inside the storage root.
func localPath(ref delivery.ObjectRef) error {
	if !ref.Valid() || !filepath.IsLocal(ref.Path) {
		return &biz.Error{Code: biz.CodeInvalid, Message: "Invalid local object reference"}
	}
	return nil
}

type contextReader struct {
	ctx    context.Context
	reader io.Reader
}

// Read stops the copy as soon as the request is cancelled.
func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(p)
}

// Put writes one object through a temporary file, verifies its size and checksum, and only then
// publishes it atomically. An existing object is never overwritten.
func (s *LocalStore) Put(ctx context.Context, ref delivery.ObjectRef, body io.Reader, meta delivery.PutMetadata) (delivery.ObjectMetadata, error) {
	if err := localPath(ref); err != nil {
		return delivery.ObjectMetadata{}, err
	}
	if meta.Size < 0 {
		return delivery.ObjectMetadata{}, &biz.Error{Code: biz.CodeInvalid, Message: "Invalid object size"}
	}
	root, err := os.OpenRoot(s.directory)
	if err != nil {
		return delivery.ObjectMetadata{}, err
	}
	defer root.Close()
	if err = root.MkdirAll(path.Dir(ref.Path), 0750); err != nil {
		return delivery.ObjectMetadata{}, err
	}
	temporary := path.Join(path.Dir(ref.Path), ".upload-"+rand.Text())
	file, err := root.OpenFile(temporary, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return delivery.ObjectMetadata{}, err
	}
	defer root.Remove(temporary)
	defer file.Close()
	hash := sha256.New()
	size, err := io.Copy(io.MultiWriter(file, hash), io.LimitReader(contextReader{ctx, body}, meta.Size+1))
	if err != nil {
		return delivery.ObjectMetadata{}, err
	}
	checksum := hex.EncodeToString(hash.Sum(nil))
	if size != meta.Size || checksum != meta.Checksum {
		return delivery.ObjectMetadata{}, &biz.Error{Code: biz.CodeConflict, Message: "Object size or checksum does not match"}
	}
	if err = file.Sync(); err != nil {
		return delivery.ObjectMetadata{}, err
	}
	if err = file.Close(); err != nil {
		return delivery.ObjectMetadata{}, err
	}
	if err = ctx.Err(); err != nil {
		return delivery.ObjectMetadata{}, err
	}
	// Link publishes the complete object atomically and refuses to overwrite an existing version.
	if err = root.Link(temporary, ref.Path); err != nil {
		return delivery.ObjectMetadata{}, err
	}
	return delivery.ObjectMetadata{Size: size, ContentType: meta.ContentType, Checksum: checksum}, nil
}

// localObject retains the metadata already checked while opening the regular file.
type localObject struct {
	*os.File
	info fs.FileInfo
}

// open resolves one stored object inside the root and refuses anything that is not a regular file.
func (s *LocalStore) open(ctx context.Context, ref delivery.ObjectRef) (*localObject, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := localPath(ref); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(s.directory)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	f, err := root.Open(ref.Path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, delivery.ErrObjectMissing
	}
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	if !info.Mode().IsRegular() {
		f.Close()
		return nil, errors.New("object is not a regular file")
	}
	return &localObject{File: f, info: info}, nil
}

// contentType inspects the file without advancing the stream used by hashing or HTTP range reads.
func (f *localObject) contentType() (string, error) {
	var header [512]byte
	n, err := f.ReadAt(header[:], 0)
	if err != nil && err != io.EOF {
		return "", err
	}
	return http.DetectContentType(header[:n]), nil
}

func (s *LocalStore) Open(ctx context.Context, ref delivery.ObjectRef) (io.ReadCloser, error) {
	return s.open(ctx, ref)
}

// Stat reports the stored size, the detected content type and the recomputed checksum.
func (s *LocalStore) Stat(ctx context.Context, ref delivery.ObjectRef) (delivery.ObjectMetadata, error) {
	f, err := s.open(ctx, ref)
	if err != nil {
		return delivery.ObjectMetadata{}, err
	}
	defer f.Close()
	contentType, err := f.contentType()
	if err != nil {
		return delivery.ObjectMetadata{}, err
	}
	hash := sha256.New()
	size, err := io.Copy(hash, contextReader{ctx, f})
	return delivery.ObjectMetadata{Size: size, ContentType: contentType, Checksum: hex.EncodeToString(hash.Sum(nil))}, err
}

// Check proves the directory is writable with a probe file.
func (s *LocalStore) Check(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	root, err := os.OpenRoot(s.directory)
	if err != nil {
		return err
	}
	defer root.Close()
	name := ".probe-" + rand.Text()
	f, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer root.Remove(name)
	_, err = f.Write([]byte("poncis"))
	closeErr := f.Close()
	return errors.Join(err, closeErr)
}

// Delete removes one object; a missing object is already the desired state.
func (s *LocalStore) Delete(ctx context.Context, ref delivery.ObjectRef) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := localPath(ref); err != nil {
		return err
	}
	root, err := os.OpenRoot(s.directory)
	if err != nil {
		return err
	}
	defer root.Close()
	err = root.Remove(ref.Path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
