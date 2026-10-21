package bootstrap

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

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
			tc.beat.PID, tc.beat.Started, tc.beat.Boot = os.Getpid(), started, boot
			if err := validateHeartbeat(tc.beat, time.Minute); (err == nil) != tc.valid {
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
