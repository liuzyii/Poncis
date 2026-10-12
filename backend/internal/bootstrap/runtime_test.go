package bootstrap

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"poncis/backend/internal/biz/delivery"
	"poncis/backend/internal/conf"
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
	cfg := conf.Config{DBSchema: "app", PublicURL: "http://example.test", SessionSecret: strings.Repeat("s", 32), StorageProvider: "local", LocalStorageDir: t.TempDir(), URLTTL: 60}
	store, err := storage.NewStorage(StorageOptions(cfg), false)
	if err != nil {
		t.Fatal(err)
	}
	body := []byte("local original")
	sum := sha256.Sum256(body)
	ref := delivery.ObjectRef{Region: "local", Bucket: "local", Key: "original.txt"}
	if _, err := store.Put(ctx, ref, bytes.NewReader(body), delivery.PutMetadata{Size: int64(len(body)), Checksum: hex.EncodeToString(sum[:])}); err != nil {
		t.Fatal(err)
	}
	signed, err := store.SignRead(ctx, ref, delivery.ReadOptions{TTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := New(db, cfg, store, nil, false)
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

func TestHeartbeatRejectsUnhealthyOrInvalidFiles(t *testing.T) {
	for _, tc := range []struct {
		name  string
		beat  Heartbeat
		valid bool
	}{
		{"healthy", Heartbeat{UpdatedAt: time.Now(), Healthy: true}, true},
		{"unhealthy", Heartbeat{UpdatedAt: time.Now(), Healthy: false}, false},
		{"stale", Heartbeat{UpdatedAt: time.Now().Add(-2 * time.Minute), Healthy: true}, false},
		{"future", Heartbeat{UpdatedAt: time.Now().Add(2 * time.Minute), Healthy: true}, false},
		{"missing_timestamp", Heartbeat{Healthy: true}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "heartbeat.json")
			raw, err := json.Marshal(tc.beat)
			if err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(path, raw, 0600); err != nil {
				t.Fatal(err)
			}
			if err = CheckHeartbeat(path, time.Minute); (err == nil) != tc.valid {
				t.Fatalf("health check valid=%v: %v", tc.valid, err)
			}
		})
	}
	path := filepath.Join(t.TempDir(), "heartbeat.json")
	if err := CheckHeartbeat(path, time.Minute); err == nil {
		t.Fatal("missing heartbeat reported healthy")
	}
	if err := os.WriteFile(path, []byte(`{"healthy":`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := CheckHeartbeat(path, time.Minute); err == nil {
		t.Fatal("corrupt heartbeat reported healthy")
	}
}

func TestHeartbeatReplacesStaleFileAndCleansTemporaryFiles(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "heartbeat.json")
	if err := os.WriteFile(path, []byte(`{"healthy":false}`), 0600); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := writeHeartbeat(path); err != nil {
			t.Fatal(err)
		}
		if err := CheckHeartbeat(path, time.Minute); err != nil {
			t.Fatal(err)
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "heartbeat.json" {
		t.Fatal("heartbeat left temporary files", entries)
	}
	// Rename failure must also remove the partial file.
	if err := writeHeartbeat(dir); err == nil {
		t.Fatal("a directory cannot be a heartbeat file")
	}
	entries, err = os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("failed write leaked files: %v, %v", entries, err)
	}
}
