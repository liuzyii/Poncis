package conf

import (
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"
)

// The test process may inherit real development settings; each case isolates its environment.
func clearConfigurationEnvironment(t *testing.T) {
	t.Helper()
	for _, key := range []string{
		"DB_HOST", "DB_PORT", "DB_NAME", "DB_USER", "DB_PASSWORD", "DB_INIT_USER", "DB_INIT_PASSWORD",
		"REDIS_ADDRESS", "REDIS_PASSWORD", "DB_SCHEMA", "DB_SSLMODE", "DB_MAX_CONNECTIONS", "PG_MAX_CONNECTIONS", "APP_PUBLIC_URL", "SESSION_SECRET",
		"STORAGE_PROVIDER", "LOCAL_STORAGE_DIR", "OSS_REGION", "OSS_ENDPOINT", "OSS_BUCKET_NAME",
		"OSS_ACCESS_KEY_ID", "OSS_ACCESS_KEY_SECRET", "OSS_SECURITY_TOKEN", "STORAGE_DOMAIN",
		"CDN_URL_KEY_A", "STORAGE_FILE_PREFIX", "STORAGE_OUTPUT_PREFIX", "OSS_PROCESS_COVER_NAME",
		"OSS_PROBE_OBJECT_KEY", "STORAGE_URL_TTL_SECONDS", "OSS_VIA_CDN", "UPLOAD_MAX_BYTES", "UPLOAD_MAX_MB",
		"LLM_REQUEST_TIMEOUT", "LLM_REASONING_EFFORT", "STORAGE_REQUEST_TIMEOUT", "TASK_RESULT_TTL", "LOG_LEVEL", "LLM_API_BASE_URL", "LLM_API_KEY", "LLM_MODEL", "WORKER_CONCURRENCY", "WORKER_HEARTBEAT_FILE",
	} {
		t.Setenv(key, "")
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
	}
}

func TestLoadUsesDefaultsOnlyForAbsentEnvironment(t *testing.T) {
	clearConfigurationEnvironment(t)
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.DBHost != "localhost" || c.DBPort != 5432 || c.DBSchema != "app" || c.PGMaxConnections != 100 || c.DBSSLMode != "prefer" || c.TaskResultTTL != 600*time.Second || c.LLMConnectTimeout != 5*time.Second || c.StorageConnectTimeout != 5*time.Second || c.LogLevel != slog.LevelInfo ||
		c.PublicURL != "http://localhost:8080" || c.StorageProvider != "oss" || c.FilePrefix != "files/" ||
		c.RedisAddress != "127.0.0.1:6379" || c.RedisPassword != "" || c.WorkerConcurrency != 8 || c.URLTTL != 900 || c.UploadLimit != 32*1024*1024 || c.LLMReasoningEffort != "none" {
		t.Fatal("missing environment did not select the documented defaults")
	}
	t.Setenv("DB_HOST", "environment-host")
	t.Setenv("DB_PORT", "55432")
	t.Setenv("APP_PUBLIC_URL", "https://example.test/")
	t.Setenv("STORAGE_PROVIDER", "local")
	t.Setenv("LOCAL_STORAGE_DIR", t.TempDir())
	t.Setenv("STORAGE_FILE_PREFIX", "")
	t.Setenv("LLM_API_KEY", "isolated-key")
	c, err = Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.DBHost != "environment-host" || c.DBPort != 55432 || c.PublicURL != "https://example.test" ||
		c.StorageProvider != "local" || c.FilePrefix != "" || c.LLMKey != "isolated-key" {
		t.Fatal("process environment, including explicit empty values, was not retained")
	}
}

func TestLoadRejectsInvalidNumericEnvironment(t *testing.T) {
	for _, tc := range []struct{ key, value string }{
		{"DB_PORT", ""}, {"DB_PORT", "not-a-number"}, {"DB_PORT", "0"}, {"DB_PORT", "-1"}, {"DB_PORT", "65536"},
		{"PG_MAX_CONNECTIONS", "262144"}, {"PG_MAX_CONNECTIONS", ""}, {"DB_MAX_CONNECTIONS", "15"}, {"WORKER_CONCURRENCY", "101"},
		{"STORAGE_URL_TTL_SECONDS", "3601"}, {"UPLOAD_MAX_MB", "33"}, {"UPLOAD_MAX_BYTES", "33554432"},
	} {
		t.Run(tc.key+"="+tc.value, func(t *testing.T) {
			clearConfigurationEnvironment(t)
			t.Setenv(tc.key, tc.value)
			if _, err := Load(); err == nil || !strings.Contains(err.Error(), tc.key) {
				t.Fatal("invalid number must identify its environment key", err)
			}
		})
	}
}

func TestLoadCanonicalizesOriginAndRejectsNonOriginAddresses(t *testing.T) {
	for _, tc := range []struct {
		address string
		valid   bool
	}{
		{"https://example.test", true},
		{"https://example.test/", true},
		{"https://example.test?", true},
		{"https://example.test#", true},
		{"https://example.test/?#", true},
		{"https://example.test///", false},
		{"https://example.test/nested", false},
		{"https://example.test/?query=value", false},
		{"https://example.test/#fragment", false},
		{"https://user@example.test", false},
	} {
		t.Run(tc.address, func(t *testing.T) {
			clearConfigurationEnvironment(t)
			t.Setenv("APP_PUBLIC_URL", tc.address)
			c, err := Load()
			if (err == nil) != tc.valid {
				t.Fatalf("origin valid=%v: %v", tc.valid, err)
			}
			if tc.valid && c.PublicURL != "https://example.test" {
				t.Fatalf("origin retains a path or empty delimiter: %q", c.PublicURL)
			}
		})
	}
}

func TestLoadValidationNeverReportsSecretValues(t *testing.T) {
	const secret = "isolated-private-value"
	for _, tc := range []struct{ key, value string }{
		{"DB_PORT", secret}, {"OSS_VIA_CDN", secret}, {"DB_SCHEMA", secret},
		{"STORAGE_PROVIDER", secret}, {"LLM_REASONING_EFFORT", secret}, {"APP_PUBLIC_URL", "https://" + secret + "@example.test"},
		{"APP_PUBLIC_URL", "https://example.test/?token=" + secret},
	} {
		t.Run(tc.key, func(t *testing.T) {
			clearConfigurationEnvironment(t)
			for _, key := range []string{"DB_PASSWORD", "DB_INIT_PASSWORD", "SESSION_SECRET", "OSS_ACCESS_KEY_SECRET", "OSS_SECURITY_TOKEN", "LLM_API_KEY"} {
				t.Setenv(key, secret)
			}
			t.Setenv(tc.key, tc.value)
			_, err := Load()
			if err == nil || strings.Contains(err.Error(), secret) {
				t.Fatal("configuration failure must not disclose a configured value")
			}
		})
	}
}

func TestConfigurationValuesAreNotSilentlyAdjusted(t *testing.T) {
	clearConfigurationEnvironment(t)
	t.Setenv("PG_MAX_CONNECTIONS", "57")
	t.Setenv("WORKER_CONCURRENCY", "8")
	t.Setenv("TASK_RESULT_TTL", "123")
	t.Setenv("LLM_REQUEST_TIMEOUT", "2")
	t.Setenv("LLM_REASONING_EFFORT", "max")
	t.Setenv("STORAGE_REQUEST_TIMEOUT", "9")
	t.Setenv("LOG_LEVEL", "debug")
	t.Setenv("UPLOAD_MAX_MB", "17")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.UploadLimit != 17*1024*1024 || c.PGMaxConnections != 57 || c.WorkerConcurrency != 8 || c.TaskResultTTL != 123*time.Second || c.LLMConnectTimeout != 2*time.Second || c.LLMReasoningEffort != "max" || c.StorageConnectTimeout != 9*time.Second || c.LogLevel != slog.LevelDebug {
		t.Fatal("explicit configuration was changed")
	}
}

func TestLoadReasoningEffortUsesOnlyExplicitSupportedLevels(t *testing.T) {
	for _, value := range []string{"none", "low", "high", "max"} {
		t.Run(value, func(t *testing.T) {
			clearConfigurationEnvironment(t)
			t.Setenv("LLM_REASONING_EFFORT", value)
			c, err := Load()
			if err != nil || c.LLMReasoningEffort != value {
				t.Fatal("configured reasoning effort was changed", c.LLMReasoningEffort, err)
			}
		})
	}
	for _, value := range []string{"", "medium", "MAX", " max", "invalid"} {
		t.Run("invalid="+value, func(t *testing.T) {
			clearConfigurationEnvironment(t)
			t.Setenv("LLM_REASONING_EFFORT", value)
			if _, err := Load(); err == nil || !strings.Contains(err.Error(), "LLM_REASONING_EFFORT") {
				t.Fatal("invalid reasoning effort must identify its environment key", err)
			}
		})
	}
}
func TestLoadRejectsExplicitInvalidDurationsAndLevels(t *testing.T) {
	for _, key := range []string{"TASK_RESULT_TTL", "LLM_REQUEST_TIMEOUT", "STORAGE_REQUEST_TIMEOUT"} {
		for _, value := range []string{"5s"} {
			t.Run(key+"="+value, func(t *testing.T) {
				clearConfigurationEnvironment(t)
				t.Setenv(key, value)
				if _, err := Load(); err == nil || !strings.Contains(err.Error(), key) {
					t.Fatal("invalid duration accepted", err)
				}
			})
		}
	}
	for _, key := range []string{"LOG_LEVEL", "DB_SSLMODE"} {
		clearConfigurationEnvironment(t)
		t.Setenv(key, "")
		if _, err := Load(); err == nil || !strings.Contains(err.Error(), key) {
			t.Fatal("explicit empty setting accepted", err)
		}
	}
}

func TestLoadRejectsUnitsInCapacityValues(t *testing.T) {
	for _, value := range []string{"32mb", "33554432"} {
		t.Run(value, func(t *testing.T) {
			clearConfigurationEnvironment(t)
			t.Setenv("UPLOAD_MAX_MB", value)
			if _, err := Load(); err == nil || !strings.Contains(err.Error(), "UPLOAD_MAX_MB") {
				t.Fatal("invalid MB quantity accepted", err)
			}
		})
	}
}

func TestIntegerQuantityBoundaries(t *testing.T) {
	const key = "ISOLATED_QUANTITY"
	const maximum = int64(1<<63-1) / int64(time.Second)
	for _, value := range []string{"", "0", "-1", "invalid", "5s", "64mb", "2500ms", "1.5", "+5", "05", "9223372037", "9223372036854775808"} {
		t.Run(value, func(t *testing.T) {
			t.Setenv(key, value)
			if _, err := integer(key, "5", maximum); err == nil {
				t.Fatal("non-integer or out-of-range quantity accepted")
			}
		})
	}
	t.Setenv(key, "9223372036")
	if got, err := integer(key, "5", maximum); err != nil || got != maximum {
		t.Fatal("valid boundary changed", got, err)
	}
}
