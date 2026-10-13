package conf

import (
	"os"
	"strings"
	"testing"
)

// The test process may inherit real development settings; each case isolates its environment.
func clearConfigurationEnvironment(t *testing.T) {
	t.Helper()
	for _, key := range []string{
		"DB_HOST", "DB_PORT", "DB_NAME", "DB_USER", "DB_PASSWORD", "DB_INIT_USER", "DB_INIT_PASSWORD",
		"DB_SCHEMA", "DB_SSLMODE", "DB_MAX_CONNECTIONS", "APP_PUBLIC_URL", "SESSION_SECRET",
		"STORAGE_PROVIDER", "LOCAL_STORAGE_DIR", "OSS_REGION", "OSS_ENDPOINT", "OSS_BUCKET_NAME",
		"OSS_ACCESS_KEY_ID", "OSS_ACCESS_KEY_SECRET", "OSS_SECURITY_TOKEN", "STORAGE_DOMAIN",
		"CDN_URL_KEY_A", "STORAGE_FILE_PREFIX", "STORAGE_OUTPUT_PREFIX", "OSS_PROCESS_COVER_NAME",
		"OSS_PROBE_OBJECT_KEY", "STORAGE_URL_TTL_SECONDS", "OSS_VIA_CDN", "UPLOAD_MAX_BYTES",
		"LLM_API_BASE_URL", "LLM_API_KEY", "LLM_MODEL", "WORKER_CONCURRENCY", "WORKER_HEARTBEAT_FILE",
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
	if c.DBHost != "localhost" || c.DBPort != 5432 || c.DBSchema != "app" || c.DBMaxConnections != 15 ||
		c.PublicURL != "http://localhost:8080" || c.StorageProvider != "oss" || c.FilePrefix != "files/" ||
		c.WorkerConcurrency != 4 || c.URLTTL != 900 || c.UploadLimit != 32*1024*1024 {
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
		{"DB_MAX_CONNECTIONS", "1001"}, {"WORKER_CONCURRENCY", "101"},
		{"STORAGE_URL_TTL_SECONDS", "3601"}, {"UPLOAD_MAX_BYTES", "33554433"},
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
		{"STORAGE_PROVIDER", secret}, {"APP_PUBLIC_URL", "https://" + secret + "@example.test"},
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
