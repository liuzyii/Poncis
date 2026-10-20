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
	"poncis/backend/internal/data/redisstore"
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
	store, err := storage.NewStorage(StorageOptions(cfg), false)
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
	memory := redisstore.New("127.0.0.1:1", "")
	defer memory.Close()
	runtime, err := New(db, cfg, store, nil, false, memory)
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
	started, boot, err := processIdentity(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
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
			tc.beat.PID, tc.beat.Started, tc.beat.Boot = os.Getpid(), started, boot
			raw, err := json.Marshal(tc.beat)
			if err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(path, raw, 0600); err != nil {
				t.Fatal(err)
			}
			if err = validateHeartbeat(tc.beat, time.Minute); (err == nil) != tc.valid {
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
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var beat Heartbeat
		if err = json.Unmarshal(raw, &beat); err != nil {
			t.Fatal(err)
		}
		if err = validateHeartbeat(beat, time.Minute); err != nil {
			t.Fatal(err)
		}
		if err = CheckHeartbeat(path, time.Minute); err == nil {
			t.Fatal("test process mistaken for worker")
		}
		beat.Started = "0"
		if err = validateHeartbeat(beat, time.Minute); err == nil {
			t.Fatal("reused PID accepted")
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

func TestConfigurationAdaptersPreserveExplicitValues(t *testing.T) {
	cfg := conf.Config{PGMaxConnections: 57, LLMConnectTimeout: 2500 * time.Millisecond, LLMReasoningEffort: "high", StorageConnectTimeout: 9 * time.Second}
	if DatabaseOptions(cfg).MaxConnections != 57 || ModelOptions(cfg).ConnectTimeout != 2500*time.Millisecond || ModelOptions(cfg).ReasoningEffort != "high" || StorageOptions(cfg).ConnectTimeout != 9*time.Second {
		t.Fatal("configuration adapter rewrote explicit value")
	}
}
