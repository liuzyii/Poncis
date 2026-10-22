package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"poncis/backend/internal/conf"
)

func TestVersionCommandDoesNotRequireRuntimeConfiguration(t *testing.T) {
	t.Setenv("TASK_RESULT_TTL", "invalid")
	previous := os.Stdout
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Stdout = previous; _ = reader.Close(); _ = writer.Close() })
	os.Stdout = writer
	if err := run(context.Background(), []string{"version"}); err != nil {
		t.Fatal(err)
	}
	_ = writer.Close()
	var actual map[string]string
	if err := json.NewDecoder(reader).Decode(&actual); err != nil || actual["version"] != version || actual["revision"] != revision {
		t.Fatal("version did not report the compiled build", actual, err)
	}
	if err := run(context.Background(), []string{"version", "ignored"}); err == nil {
		t.Fatal("version accepted ignored arguments")
	}
}

func clearRemovedCLIEnvironment(t *testing.T) {
	t.Helper()
	for _, key := range []string{"DB_MAX_CONNECTIONS", "UPLOAD_MAX_BYTES"} {
		t.Setenv(key, "")
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCommandArgumentsRejectIgnoredValuesBeforeIO(t *testing.T) {
	clearRemovedCLIEnvironment(t)
	for key, value := range map[string]string{
		"APP_PUBLIC_URL": "http://example.test", "DB_SCHEMA": "app", "STORAGE_PROVIDER": "oss",
		"DB_PORT": "1", "PG_MAX_CONNECTIONS": "100", "DB_SSLMODE": "disable", "WORKER_CONCURRENCY": "8",
		"TASK_RESULT_TTL": "600", "LLM_REQUEST_TIMEOUT": "5", "STORAGE_REQUEST_TIMEOUT": "5", "LOG_LEVEL": "info",
		"STORAGE_URL_TTL_SECONDS": "900", "UPLOAD_MAX_MB": "32", "OSS_VIA_CDN": "false",
	} {
		t.Setenv(key, value)
	}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"server", "unexpected"}, "server takes only flags"},
		{[]string{"worker", "unexpected"}, "worker takes no arguments"},
		{[]string{"user", "create", "positional-password"}, "user create takes only flags"},
		{[]string{"storage", "check", "unexpected"}, "storage check takes only flags"},
		{[]string{"healthcheck", "server", "unexpected"}, "healthcheck takes only flags"},
		{[]string{"storage", "check", "--timeout=0"}, "positive timeout"},
		{[]string{"healthcheck", "worker", "--max-heartbeat-age=-1s"}, "positive heartbeat age"},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			if err := run(context.Background(), tc.args); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want %q, got %v", tc.want, err)
			}
		})
	}
}

func TestConfiguredLogLevelFiltersLowerPriorityMessages(t *testing.T) {
	previous := slog.Default()
	t.Cleanup(func() { slog.SetDefault(previous) })
	clearRemovedCLIEnvironment(t)
	t.Setenv("LOG_LEVEL", "warn")
	if err := run(context.Background(), []string{"invalid-command"}); err == nil {
		t.Fatal("expected invalid command")
	}
	if slog.Default().Enabled(context.Background(), slog.LevelInfo) || !slog.Default().Enabled(context.Background(), slog.LevelWarn) {
		t.Fatal("LOG_LEVEL was not applied to the runtime logger")
	}
}

func TestCommandRejectsTimeUnitsInNumericEnvironment(t *testing.T) {
	clearRemovedCLIEnvironment(t)
	t.Setenv("TASK_RESULT_TTL", "600s")
	if err := run(context.Background(), []string{"invalid-command"}); err == nil || !strings.Contains(err.Error(), "TASK_RESULT_TTL") {
		t.Fatal("CLI must reject a unit-suffixed value before dispatch", err)
	}
}

func TestServerHealthcheckUsesReadinessStatusAndCancellation(t *testing.T) {
	for _, status := range []int{http.StatusOK, http.StatusServiceUnavailable} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet || r.URL.Path != "/readyz" {
				t.Error("healthcheck did not use the readiness endpoint")
			}
			w.WriteHeader(status)
		}))
		err := healthcheck(context.Background(), conf.Config{}, []string{"server", "--url=" + server.URL + "/readyz"})
		server.Close()
		if (err == nil) != (status == http.StatusOK) {
			t.Fatalf("status %d: %v", status, err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := healthcheck(ctx, conf.Config{}, []string{"server"})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("healthcheck lost cancellation: %v", err)
	}
}
