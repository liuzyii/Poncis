package storage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/delivery"
	"strings"
	"testing"
	"time"
)

func TestStorageImmutableSignedObjectContract(t *testing.T) {
	store, err := NewStorage(Config{StorageProvider: "local", LocalStorageDir: t.TempDir(), PublicURL: "http://example.test", SessionSecret: strings.Repeat("s", 32)}, false)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	body := []byte("本地原稿\n")
	sum := sha256.Sum256(body)
	meta := delivery.PutMetadata{Size: int64(len(body)), ContentType: "text/plain", Checksum: hex.EncodeToString(sum[:])}
	ref := delivery.ObjectRef{Region: "local", Bucket: "local", Key: "files/原稿.txt"}
	if err = store.Check(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err = store.Put(ctx, ref, bytes.NewReader(body), meta); err != nil {
		t.Fatal(err)
	}
	if _, err = store.Put(ctx, ref, bytes.NewReader(body), meta); err == nil {
		t.Fatal("immutable object overwritten")
	}
	stored, err := store.Stat(ctx, ref)
	if err != nil || stored.Checksum != meta.Checksum || stored.Size != meta.Size {
		t.Fatal(stored, err)
	}
	signed, err := store.SignRead(ctx, ref, delivery.ReadOptions{TTL: time.Minute, DownloadName: "原稿.txt"})
	if err != nil {
		t.Fatal(err)
	}
	handler, ok := store.(http.Handler)
	if !ok {
		t.Fatal("local storage must implement the HTTP handler used by bootstrap")
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest("GET", signed.URL, nil))
	if response.Code != 200 || response.Body.String() != string(body) || !strings.Contains(response.Header().Get("Content-Disposition"), "attachment") {
		t.Fatal(response.Code, response.Body.String())
	}
	parsed, err := url.Parse(signed.URL)
	if err != nil {
		t.Fatal(err)
	}
	query := parsed.Query()
	query.Set("key", "files/other.txt")
	parsed.RawQuery = query.Encode()
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest("GET", parsed.String(), nil))
	if response.Code != 403 {
		t.Fatal("altered signed reference accepted", response.Code)
	}
	bad := meta
	bad.Checksum = "wrong"
	badRef := ref
	badRef.Key = "failed.txt"
	_, err = store.Put(ctx, badRef, bytes.NewReader(body), bad)
	var failure *biz.Error
	if !errors.As(err, &failure) || failure.Code != biz.CodeConflict {
		t.Fatal("integrity error protocol changed", err)
	}
	if _, err = store.Stat(ctx, badRef); !errors.Is(err, delivery.ErrObjectMissing) {
		t.Fatal("failed upload published", err)
	}
	badRef.Key = "../outside"
	if _, err = store.Open(ctx, badRef); err == nil {
		t.Fatal("unsafe path accepted")
	}
	original, err := store.Open(ctx, ref)
	if err != nil {
		t.Fatal(err)
	}
	read, err := io.ReadAll(original)
	original.Close()
	if err != nil || !bytes.Equal(read, body) {
		t.Fatal(err)
	}
	foreign := delivery.ObjectRef{Region: "cn-chengdu", Bucket: "old-production", Key: "original.jpg"}
	_, err = store.Open(ctx, foreign)
	if !errors.As(err, &failure) || failure.Code != biz.CodeUnavailable {
		t.Fatal("OSS reference redirected into local", err)
	}
	if err = store.Delete(ctx, ref); err != nil {
		t.Fatal(err)
	}
	if err = store.Delete(ctx, ref); err != nil {
		t.Fatal("delete not idempotent", err)
	}
	if _, err = store.Stat(ctx, ref); !errors.Is(err, delivery.ErrObjectMissing) {
		t.Fatal(err)
	}
}
