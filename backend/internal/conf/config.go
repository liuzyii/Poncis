// Package conf reads process configuration independently of transport and infrastructure adapters.
package conf

import (
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	DBHost     string
	DBPort     uint16
	DBName     string
	DBUser     string
	DBPassword string
	// Initialization runs as the owning role; the runtime role is never the owner.
	InitDBUser            string
	InitDBPassword        string
	DBSchema              string
	DBSSLMode             string
	PGMaxConnections      int32
	PublicURL             string
	SessionSecret         string
	RedisAddress          string
	RedisPassword         string
	StorageProvider       string
	LocalStorageDir       string
	OSSRegion             string
	OSSEndpoint           string
	OSSBucket             string
	OSSKeyID              string
	OSSKeySecret          string
	OSSToken              string
	StorageDomain         string
	OSSViaCDN             bool
	CDNKey                string
	FilePrefix            string
	OutputPrefix          string
	CoverStyle            string
	ProbeKey              string
	URLTTL                int
	LLMBaseURL            string
	LLMKey                string
	LLMModel              string
	LLMReasoningEffort    string
	LLMConnectTimeout     time.Duration
	StorageConnectTimeout time.Duration
	TaskResultTTL         time.Duration
	LogLevel              slog.Level
	WorkerConcurrency     int
	HeartbeatFile         string
	UploadLimit           int64
}

func env(name, fallback string) string {
	if value, found := os.LookupEnv(name); found {
		return value
	}
	return fallback
}

// Environment quantities use plain positive integers. Units belong to the
// setting contract: seconds for time and MB (1024² bytes) for capacity.
func integer(name, fallback string, maximum int64) (int64, error) {
	raw := env(name, fallback)
	value, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || raw == "" || raw[0] < '1' || raw[0] > '9' || value <= 0 || value > maximum {
		return 0, fmt.Errorf("%s must be an integer between 1 and %d", name, maximum)
	}
	return value, nil
}

// Load reads only the process environment. Deployment injects one selected environment.
// An explicitly empty environment value remains empty instead of selecting the default.
func Load() (Config, error) {
	c := Config{
		DBHost: env("DB_HOST", "localhost"), DBName: env("DB_NAME", "poncis"),
		DBUser: env("DB_USER", "poncis"), DBPassword: env("DB_PASSWORD", ""),
		InitDBUser: env("DB_INIT_USER", ""), InitDBPassword: env("DB_INIT_PASSWORD", ""),
		DBSchema: env("DB_SCHEMA", "app"), DBSSLMode: env("DB_SSLMODE", "prefer"),
		PublicURL: env("APP_PUBLIC_URL", "http://localhost:8080"), SessionSecret: env("SESSION_SECRET", ""),
		RedisAddress: env("REDIS_ADDRESS", "127.0.0.1:6379"), RedisPassword: env("REDIS_PASSWORD", ""),
		StorageProvider: env("STORAGE_PROVIDER", "oss"), LocalStorageDir: env("LOCAL_STORAGE_DIR", ""),
		OSSRegion: env("OSS_REGION", ""), OSSEndpoint: env("OSS_ENDPOINT", ""),
		OSSBucket: env("OSS_BUCKET_NAME", ""), OSSKeyID: env("OSS_ACCESS_KEY_ID", ""),
		OSSKeySecret: env("OSS_ACCESS_KEY_SECRET", ""), OSSToken: env("OSS_SECURITY_TOKEN", ""),
		StorageDomain: env("STORAGE_DOMAIN", ""), CDNKey: env("CDN_URL_KEY_A", ""),
		FilePrefix: env("STORAGE_FILE_PREFIX", "files/"), OutputPrefix: env("STORAGE_OUTPUT_PREFIX", "outputs/"),
		CoverStyle: env("OSS_PROCESS_COVER_NAME", "cover"), ProbeKey: env("OSS_PROBE_OBJECT_KEY", ""),
		LLMBaseURL: env("LLM_API_BASE_URL", ""), LLMKey: env("LLM_API_KEY", ""), LLMModel: env("LLM_MODEL", ""),
		LLMReasoningEffort: env("LLM_REASONING_EFFORT", "none"),
		HeartbeatFile:      env("WORKER_HEARTBEAT_FILE", "/tmp/worker-heartbeat.json"),
	}
	var port, connections, concurrency, ttl, limit int
	switch c.LLMReasoningEffort {
	case "none", "low", "high", "max":
	default:
		return c, errors.New("LLM_REASONING_EFFORT must be none, low, high or max")
	}
	if _, present := os.LookupEnv("DB_MAX_CONNECTIONS"); present {
		return c, errors.New("DB_MAX_CONNECTIONS was removed; use PG_MAX_CONNECTIONS for the shared instance limit")
	}
	if _, present := os.LookupEnv("UPLOAD_MAX_BYTES"); present {
		return c, errors.New("UPLOAD_MAX_BYTES was removed; use UPLOAD_MAX_MB with an integer MB value")
	}
	for _, number := range []struct {
		name     string
		fallback string
		max      int
		target   *int
	}{
		{"DB_PORT", "5432", 65535, &port},
		{"PG_MAX_CONNECTIONS", "100", 262143, &connections},
		{"WORKER_CONCURRENCY", "8", 100, &concurrency},
		{"STORAGE_URL_TTL_SECONDS", "900", 3600, &ttl},
		{"UPLOAD_MAX_MB", "32", 32, &limit},
	} {
		value, err := integer(number.name, number.fallback, int64(number.max))
		if err != nil {
			return c, err
		}
		*number.target = int(value)
	}
	c.DBPort, c.PGMaxConnections = uint16(port), int32(connections)
	c.WorkerConcurrency, c.URLTTL, c.UploadLimit = concurrency, ttl, int64(limit)*1024*1024
	for _, setting := range []struct {
		name, fallback string
		target         *time.Duration
	}{
		{"TASK_RESULT_TTL", "600", &c.TaskResultTTL},
		{"LLM_REQUEST_TIMEOUT", "5", &c.LLMConnectTimeout},
		{"STORAGE_REQUEST_TIMEOUT", "5", &c.StorageConnectTimeout},
	} {
		seconds, err := integer(setting.name, setting.fallback, int64(1<<63-1)/int64(time.Second))
		if err != nil {
			return c, err
		}
		*setting.target = time.Duration(seconds) * time.Second
	}
	switch strings.ToLower(env("LOG_LEVEL", "info")) {
	case "debug":
		c.LogLevel = slog.LevelDebug
	case "info":
		c.LogLevel = slog.LevelInfo
	case "warn":
		c.LogLevel = slog.LevelWarn
	case "error":
		c.LogLevel = slog.LevelError
	default:
		return c, errors.New("LOG_LEVEL must be debug, info, warn or error")
	}
	var err error
	c.OSSViaCDN, err = strconv.ParseBool(env("OSS_VIA_CDN", "false"))
	if err != nil {
		return c, errors.New("OSS_VIA_CDN must be a boolean")
	}
	if host, port, err := net.SplitHostPort(c.RedisAddress); err != nil || host == "" || port == "" {
		return c, errors.New("REDIS_ADDRESS must be host:port")
	}
	if c.DBSchema != "app" {
		return c, errors.New("DB_SCHEMA must be app")
	}
	switch c.DBSSLMode {
	case "disable", "allow", "prefer", "require", "verify-ca", "verify-full":
	default:
		return c, errors.New("DB_SSLMODE must be a valid PostgreSQL SSL mode")
	}
	if c.StorageProvider != "local" && c.StorageProvider != "oss" {
		return c, errors.New("STORAGE_PROVIDER must be local or oss")
	}
	if c.StorageProvider == "local" && c.LocalStorageDir == "" {
		return c, errors.New("LOCAL_STORAGE_DIR required for local storage")
	}
	u, err := url.Parse(c.PublicURL)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return c, errors.New("APP_PUBLIC_URL must be an HTTP(S) origin")
	}
	c.PublicURL = u.Scheme + "://" + u.Host
	return c, nil
}
