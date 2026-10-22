package storage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"image"
	"image/png"
	"io"
	"net/url"
	"strings"
	"testing"
	"time"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/delivery"
)

func TestStorageRejectsImplicitProvider(t *testing.T) {
	for _, optional := range []bool{false, true} {
		if _, err := NewStorage(Config{}, optional); err == nil {
			t.Fatal("adapter supplied an implicit storage provider", optional)
		}
	}
}

func TestStorageImmutableSignedObjectContract(t *testing.T) {
	store, err := NewStorage(Config{StorageProvider: "local", LocalStorageDir: t.TempDir(), LocalReadURL: "http://example.test/signed-object", SessionSecret: strings.Repeat("s", 32)}, false)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	body := []byte("本地原稿\n")
	sum := sha256.Sum256(body)
	meta := delivery.PutMetadata{Size: int64(len(body)), ContentType: "text/plain", Checksum: hex.EncodeToString(sum[:])}
	ref := delivery.ObjectRef{Path: "files/原稿.txt"}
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
	reader, ok := store.(delivery.SignedObjectReader)
	if !ok {
		t.Fatal("local storage must provide signed reads")
	}
	parsed, err := url.Parse(signed.URL)
	if err != nil || parsed.Path != "/signed-object" {
		t.Fatal(err)
	}
	object, err := reader.OpenSigned(ctx, parsed.RawQuery)
	if err != nil {
		t.Fatal(err)
	}
	read, err := io.ReadAll(object.Body)
	object.Body.Close()
	if err != nil || !bytes.Equal(read, body) || object.Name != "原稿.txt" || object.DownloadName != "原稿.txt" || object.ContentType != "text/plain; charset=utf-8" || object.ModifiedAt.IsZero() {
		t.Fatal("signed object differs from stored original", object, err)
	}
	query := parsed.Query()
	query.Set("path", "files/other.txt")
	_, err = reader.OpenSigned(ctx, query.Encode())
	var failure *biz.Error
	if !errors.As(err, &failure) || failure.Code != biz.CodeForbidden {
		t.Fatal("altered signed reference accepted", err)
	}
	query = parsed.Query()
	query.Set("expires", "1")
	query.Del("signature")
	query.Set("signature", store.(*LocalStore).signature(query))
	_, err = reader.OpenSigned(ctx, query.Encode())
	if !errors.As(err, &failure) || failure.Code != biz.CodeForbidden {
		t.Fatal("expired signed reference accepted", err)
	}
	bad := meta
	bad.Checksum = "wrong"
	badRef := ref
	badRef.Path = "failed.txt"
	_, err = store.Put(ctx, badRef, bytes.NewReader(body), bad)
	if !errors.As(err, &failure) || failure.Code != biz.CodeConflict {
		t.Fatal("integrity error protocol changed", err)
	}
	if _, err = store.Stat(ctx, badRef); !errors.Is(err, delivery.ErrObjectMissing) {
		t.Fatal("failed upload published", err)
	}
	badRef.Path = "../outside"
	if _, err = store.Open(ctx, badRef); err == nil {
		t.Fatal("unsafe path accepted")
	}
	original, err := store.Open(ctx, ref)
	if err != nil {
		t.Fatal(err)
	}
	read, err = io.ReadAll(original)
	original.Close()
	if err != nil || !bytes.Equal(read, body) {
		t.Fatal(err)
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

func TestStorageConfigurationOwnsLocation(t *testing.T) {
	ctx := context.Background()
	ref := delivery.ObjectRef{Path: "files/same-path.txt"}
	t.Run("local endpoint", func(t *testing.T) {
		cfg := Config{LocalStorageDir: t.TempDir(), SessionSecret: strings.Repeat("s", 32)}
		for _, endpoint := range []string{"", "/read", "ftp://example.test/read", "http://user@example.test/read", "http://example.test/read?path=untrusted", "http://example.test/read?", "http://example.test/read#fragment"} {
			cfg.LocalReadURL = endpoint
			if _, err := NewLocal(cfg); err == nil {
				t.Fatal("unsafe local read endpoint accepted", endpoint)
			}
		}
	})
	t.Run("local roots", func(t *testing.T) {
		var stores [2]delivery.ObjectStore
		for i, contents := range []string{"development contents", "production contents"} {
			var err error
			stores[i], err = NewStorage(Config{
				StorageProvider: "local", LocalStorageDir: t.TempDir(), LocalReadURL: "http://example.test/signed-object", SessionSecret: strings.Repeat("s", 32),
				// An unused OSS setting must not create an additional adapter.
				OSSEndpoint: "invalid-unused-endpoint",
			}, false)
			if err != nil {
				t.Fatal(err)
			}
			if _, ok := stores[i].(*LocalStore); !ok {
				t.Fatal("local configuration did not select the local adapter")
			}
			digest := sha256.Sum256([]byte(contents))
			if _, err := stores[i].Put(ctx, ref, strings.NewReader(contents), delivery.PutMetadata{Size: int64(len(contents)), Checksum: hex.EncodeToString(digest[:])}); err != nil {
				t.Fatal(err)
			}
		}
		for i, expected := range []string{"development contents", "production contents"} {
			body, err := stores[i].Open(ctx, ref)
			if err != nil {
				t.Fatal(err)
			}
			contents, err := io.ReadAll(body)
			body.Close()
			if err != nil || string(contents) != expected {
				t.Fatalf("same path leaked across storage roots: %q, %v", contents, err)
			}
		}
	})
	t.Run("OSS buckets", func(t *testing.T) {
		for _, bucket := range []string{"development-bucket", "production-bucket"} {
			cfg := isolatedOSSConfig()
			cfg.StorageProvider, cfg.OSSBucket = "oss", bucket
			cfg.LocalStorageDir = "invalid-unused-relative-root"
			store, err := NewStorage(cfg, false)
			if err != nil {
				t.Fatal(err)
			}
			if _, ok := store.(*OSSStore); !ok {
				t.Fatal("OSS configuration did not select the OSS adapter")
			}
			if _, ok := store.(delivery.SignedObjectReader); ok {
				t.Fatal("OSS configuration unexpectedly exposed local signed reads")
			}
			signed, err := store.SignRead(ctx, ref, delivery.ReadOptions{TTL: time.Minute})
			if err != nil {
				t.Fatal(err)
			}
			u, err := url.Parse(signed.URL)
			if err != nil || u.Host != bucket+".oss-cn-chengdu.aliyuncs.com" || u.Path != "/"+ref.Path {
				t.Fatalf("configured bucket did not own the same path: %q, %v", signed.URL, err)
			}
		}
	})
}

func TestLocalCoverPreservesTheCompleteOriginalImage(t *testing.T) {
	store, err := NewLocal(Config{LocalStorageDir: t.TempDir(), LocalReadURL: "http://example.test/signed-object", SessionSecret: strings.Repeat("s", 32)})
	if err != nil {
		t.Fatal(err)
	}
	var body bytes.Buffer
	if err := png.Encode(&body, image.NewRGBA(image.Rect(0, 0, 2, 3))); err != nil {
		t.Fatal(err)
	}
	ref := delivery.ObjectRef{Path: "files/original.png"}
	digest := sha256.Sum256(body.Bytes())
	if _, err := store.Put(context.Background(), ref, bytes.NewReader(body.Bytes()), delivery.PutMetadata{Size: int64(body.Len()), ContentType: "image/png", Checksum: hex.EncodeToString(digest[:])}); err != nil {
		t.Fatal(err)
	}
	for _, cover := range []bool{false, true} {
		signed, err := store.SignRead(context.Background(), ref, delivery.ReadOptions{TTL: time.Minute, Cover: cover})
		if err != nil {
			t.Fatal(err)
		}
		parsed, err := url.Parse(signed.URL)
		if err != nil {
			t.Fatal(err)
		}
		object, err := store.OpenSigned(context.Background(), parsed.RawQuery)
		if err != nil {
			t.Fatal(err)
		}
		contents, err := io.ReadAll(object.Body)
		object.Body.Close()
		if err != nil || !bytes.Equal(contents, body.Bytes()) || object.ContentType != "image/png" {
			t.Fatalf("cover=%v changed the local original: %v", cover, err)
		}
	}
}
