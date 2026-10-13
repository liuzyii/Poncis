package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"poncis/backend/internal/conf"
)

func TestCommandArgumentsRejectIgnoredValuesBeforeIO(t *testing.T) {
	for key, value := range map[string]string{
		"APP_PUBLIC_URL": "http://example.test", "DB_SCHEMA": "app", "STORAGE_PROVIDER": "oss",
		"DB_PORT": "1", "DB_MAX_CONNECTIONS": "15", "WORKER_CONCURRENCY": "4",
		"STORAGE_URL_TTL_SECONDS": "900", "UPLOAD_MAX_BYTES": "33554432", "OSS_VIA_CDN": "false",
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
