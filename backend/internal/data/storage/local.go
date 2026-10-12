package storage

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/delivery"
)

// Local references reuse the physical location fields without changing legacy OSS references.
const localLocation = "local"

type LocalStore struct {
	directory string
	publicURL string
	secret    string
}

// NewLocal validates the local transport settings and prepares the directory it will serve from.
func NewLocal(cfg Config) (*LocalStore, error) {
	if !filepath.IsAbs(cfg.LocalStorageDir) || len(cfg.SessionSecret) < 32 {
		return nil, &biz.Error{Code: biz.CodeInvalid, Message: "Local storage requires an absolute directory and SESSION_SECRET of at least 32 bytes"}
	}
	u, err := url.Parse(cfg.PublicURL)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.Trim(u.Path, "/") != "" {
		return nil, &biz.Error{Code: biz.CodeInvalid, Message: "Local storage requires an HTTP(S) public origin"}
	}
	if err = os.MkdirAll(cfg.LocalStorageDir, 0750); err != nil {
		return nil, err
	}
	return &LocalStore{directory: cfg.LocalStorageDir, publicURL: strings.TrimSuffix(cfg.PublicURL, "/"), secret: cfg.SessionSecret}, nil
}

// localKey accepts only a clean relative path inside the storage root.
func localKey(ref delivery.ObjectRef) error {
	if ref.Region != localLocation || ref.Bucket != localLocation || ref.VersionID != nil || ref.Key == "" || ref.Key == "." || strings.ContainsAny(ref.Key, "\\\x00") || !filepath.IsLocal(ref.Key) || path.Clean(ref.Key) != ref.Key {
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
	if err := localKey(ref); err != nil {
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
	if err = root.MkdirAll(path.Dir(ref.Key), 0750); err != nil {
		return delivery.ObjectMetadata{}, err
	}
	temporary := path.Join(path.Dir(ref.Key), ".upload-"+rand.Text())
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
	if err = root.Link(temporary, ref.Key); err != nil {
		return delivery.ObjectMetadata{}, err
	}
	return delivery.ObjectMetadata{Size: size, ContentType: meta.ContentType, Checksum: checksum}, nil
}

// open resolves one stored object inside the root and refuses anything that is not a regular file.
func (s *LocalStore) open(ctx context.Context, ref delivery.ObjectRef) (*os.File, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := localKey(ref); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(s.directory)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	f, err := root.Open(ref.Key)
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
	return f, nil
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
	header := make([]byte, 512)
	n, err := f.Read(header)
	if err != nil && err != io.EOF {
		return delivery.ObjectMetadata{}, err
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		return delivery.ObjectMetadata{}, err
	}
	hash := sha256.New()
	size, err := io.Copy(hash, contextReader{ctx, f})
	return delivery.ObjectMetadata{Size: size, ContentType: http.DetectContentType(header[:n]), Checksum: hex.EncodeToString(hash.Sum(nil))}, err
}

// signature covers the sorted query of a local read URL.
func (s *LocalStore) signature(q url.Values) string {
	hash := hmac.New(sha256.New, []byte(s.secret))
	hash.Write([]byte("poncis-local-read\n" + q.Encode()))
	return hex.EncodeToString(hash.Sum(nil))
}

// SignRead issues a short-lived signed read URL for one stored object.
func (s *LocalStore) SignRead(ctx context.Context, ref delivery.ObjectRef, opt delivery.ReadOptions) (delivery.SignedURL, error) {
	if err := ctx.Err(); err != nil {
		return delivery.SignedURL{}, err
	}
	if err := localKey(ref); err != nil {
		return delivery.SignedURL{}, err
	}
	if opt.TTL <= 0 || opt.TTL > time.Hour {
		return delivery.SignedURL{}, &biz.Error{Code: biz.CodeInvalid, Message: "Invalid URL TTL"}
	}
	expires := time.Now().UTC().Add(opt.TTL).Truncate(time.Second)
	q := url.Values{"key": {ref.Key}, "expires": {strconv.FormatInt(expires.Unix(), 10)}}
	if opt.DownloadName != "" {
		q.Set("download", opt.DownloadName)
	}
	q.Set("signature", s.signature(q))
	return delivery.SignedURL{URL: s.publicURL + "/api/storage/read?" + q.Encode(), ExpiresAt: expires}, nil
}

// ServeHTTP serves the signed URL. The URL is a short-lived capability, issued only after
// asset authorization, exactly like an OSS URL.
func (s *LocalStore) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.WriteHeader(405)
		return
	}
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		http.Error(w, "Invalid signed URL", 403)
		return
	}
	for key, values := range q {
		if len(values) != 1 || (key != "key" && key != "expires" && key != "download" && key != "signature") {
			http.Error(w, "Invalid signed URL", 403)
			return
		}
	}
	signature := q.Get("signature")
	q.Del("signature")
	expires, err := strconv.ParseInt(q.Get("expires"), 10, 64)
	if err != nil || expires <= time.Now().Unix() || !hmac.Equal([]byte(signature), []byte(s.signature(q))) {
		http.Error(w, "Signed URL expired or invalid", 403)
		return
	}
	f, err := s.open(r.Context(), delivery.ObjectRef{Region: localLocation, Bucket: localLocation, Key: q.Get("key")})
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		http.NotFound(w, r)
		return
	}
	header := make([]byte, 512)
	n, err := f.Read(header)
	if err != nil && err != io.EOF {
		http.Error(w, "Read failed", 500)
		return
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		http.Error(w, "Read failed", 500)
		return
	}
	contentType := http.DetectContentType(header[:n])
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	name := q.Get("download")
	// Uploaded HTML/SVG and other active formats must never execute on the application's origin.
	if name != "" || (contentType != "image/jpeg" && contentType != "image/png" && contentType != "image/gif" && contentType != "image/webp") {
		if name == "" {
			name = path.Base(q.Get("key"))
		}
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
		w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'")
	}
	http.ServeContent(w, r, path.Base(q.Get("key")), info.ModTime(), f)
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
	if err := localKey(ref); err != nil {
		return err
	}
	root, err := os.OpenRoot(s.directory)
	if err != nil {
		return err
	}
	defer root.Close()
	err = root.Remove(ref.Key)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
