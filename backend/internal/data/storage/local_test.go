package storage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"poncis/backend/internal/biz/delivery"
)

type cancelledFinalRead struct {
	body   []byte
	cancel context.CancelFunc
}

func (r *cancelledFinalRead) Read(buffer []byte) (int, error) {
	n := copy(buffer, r.body)
	r.body = r.body[n:]
	if len(r.body) == 0 {
		r.cancel()
		return n, io.EOF
	}
	return n, nil
}

func TestLocalPutDoesNotPublishAfterFinalReadCancels(t *testing.T) {
	directory := t.TempDir()
	store, err := NewLocal(Config{LocalStorageDir: directory, PublicURL: "http://example.test", SessionSecret: strings.Repeat("s", 32)})
	if err != nil {
		t.Fatal(err)
	}
	body := []byte("complete synthetic original")
	digest := sha256.Sum256(body)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ref := delivery.ObjectRef{Region: "local", Bucket: "local", Key: "files/cancelled.txt"}
	_, err = store.Put(ctx, ref, &cancelledFinalRead{body: body, cancel: cancel}, delivery.PutMetadata{
		Size: int64(len(body)), ContentType: "text/plain", Checksum: hex.EncodeToString(digest[:]),
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled final read published an object: %v", err)
	}
	if _, err = store.Stat(context.Background(), ref); !errors.Is(err, delivery.ErrObjectMissing) {
		t.Fatalf("cancelled upload remained readable: %v", err)
	}
	entries, err := os.ReadDir(filepath.Join(directory, "files"))
	if err != nil || len(entries) != 0 {
		t.Fatalf("cancelled upload left temporary objects: %v, %v", entries, err)
	}
}
