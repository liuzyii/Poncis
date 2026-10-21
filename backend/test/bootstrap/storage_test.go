package bootstrap_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"poncis/backend/internal/biz/delivery"
	"poncis/backend/internal/bootstrap"
	"poncis/backend/internal/conf"
	redisdata "poncis/backend/internal/data/redis"
	"poncis/backend/internal/data/storage"
)

func TestAPIServesSignedLocalObject(t *testing.T) {
	// Assembly and the signed object route need no database connection. If either starts
	// querying PostgreSQL, this deliberately unreachable pool exposes that dependency.
	ctx := context.Background()
	db, err := pgxpool.New(ctx, "postgres://127.0.0.1:1/unused?connect_timeout=1")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	cfg := conf.Config{TaskResultTTL: 600 * time.Second, LLMConnectTimeout: 5 * time.Second, StorageConnectTimeout: 5 * time.Second, DBSchema: "app", PublicURL: "http://example.test", SessionSecret: strings.Repeat("s", 32), StorageProvider: "local", LocalStorageDir: t.TempDir(), URLTTL: 60, WorkerConcurrency: 1}
	store, err := storage.NewStorage(bootstrap.StorageOptions(cfg), false)
	if err != nil {
		t.Fatal(err)
	}
	body := []byte("local original")
	sum := sha256.Sum256(body)
	ref := delivery.ObjectRef{Path: "original.txt"}
	if _, err := store.Put(ctx, ref, bytes.NewReader(body), delivery.PutMetadata{Size: int64(len(body)), Checksum: hex.EncodeToString(sum[:])}); err != nil {
		t.Fatal(err)
	}
	signed, err := store.SignRead(ctx, ref, delivery.ReadOptions{TTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	memory := redisdata.New("127.0.0.1:1", "")
	defer memory.Close()
	runtime, err := bootstrap.New(db, cfg, store, nil, false, memory)
	if err != nil {
		t.Fatal(err)
	}
	httpAPI, err := runtime.API()
	if err != nil {
		t.Fatal(err)
	}
	response := httptest.NewRecorder()
	httpAPI.Handler().ServeHTTP(response, httptest.NewRequest("GET", signed.URL, nil))
	if response.Code != 200 || !bytes.Equal(response.Body.Bytes(), body) {
		t.Fatalf("assembled local download: status %d, body %q", response.Code, response.Body.String())
	}
}
