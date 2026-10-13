// Package conf reads process configuration independently of transport and infrastructure adapters.
package conf

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
)

type Config struct {
	DBHost     string
	DBPort     uint16
	DBName     string
	DBUser     string
	DBPassword string
	// Initialization runs as the owning role; the runtime role is never the owner.
	InitDBUser        string
	InitDBPassword    string
	DBSchema          string
	DBSSLMode         string
	DBMaxConnections  int32
	PublicURL         string
	SessionSecret     string
	StorageProvider   string
	LocalStorageDir   string
	OSSRegion         string
	OSSEndpoint       string
	OSSBucket         string
	OSSKeyID          string
	OSSKeySecret      string
	OSSToken          string
	StorageDomain     string
	OSSViaCDN         bool
	CDNKey            string
	FilePrefix        string
	OutputPrefix      string
	CoverStyle        string
	ProbeKey          string
	URLTTL            int
	LLMBaseURL        string
	LLMKey            string
	LLMModel          string
	WorkerConcurrency int
	HeartbeatFile     string
	UploadLimit       int64
}

func env(name, fallback string) string {
	if value, found := os.LookupEnv(name); found {
		return value
	}
	return fallback
}

// Load reads only the process environment. Deployment chooses dev.env before product.env.
// An explicitly empty environment value remains empty instead of selecting the default.
func Load() (Config, error) {
	c := Config{
		DBHost: env("DB_HOST", "localhost"), DBName: env("DB_NAME", "poncis"),
		DBUser: env("DB_USER", "poncis"), DBPassword: env("DB_PASSWORD", ""),
		InitDBUser: env("DB_INIT_USER", ""), InitDBPassword: env("DB_INIT_PASSWORD", ""),
		DBSchema: env("DB_SCHEMA", "app"), DBSSLMode: env("DB_SSLMODE", ""),
		PublicURL: env("APP_PUBLIC_URL", "http://localhost:8080"), SessionSecret: env("SESSION_SECRET", ""),
		StorageProvider: env("STORAGE_PROVIDER", "oss"), LocalStorageDir: env("LOCAL_STORAGE_DIR", ""),
		OSSRegion: env("OSS_REGION", ""), OSSEndpoint: env("OSS_ENDPOINT", ""),
		OSSBucket: env("OSS_BUCKET_NAME", ""), OSSKeyID: env("OSS_ACCESS_KEY_ID", ""),
		OSSKeySecret: env("OSS_ACCESS_KEY_SECRET", ""), OSSToken: env("OSS_SECURITY_TOKEN", ""),
		StorageDomain: env("STORAGE_DOMAIN", ""), CDNKey: env("CDN_URL_KEY_A", ""),
		FilePrefix: env("STORAGE_FILE_PREFIX", "files/"), OutputPrefix: env("STORAGE_OUTPUT_PREFIX", "outputs/"),
		CoverStyle: env("OSS_PROCESS_COVER_NAME", "cover"), ProbeKey: env("OSS_PROBE_OBJECT_KEY", ""),
		LLMBaseURL: env("LLM_API_BASE_URL", ""), LLMKey: env("LLM_API_KEY", ""), LLMModel: env("LLM_MODEL", ""),
		HeartbeatFile: env("WORKER_HEARTBEAT_FILE", "/tmp/worker-heartbeat.json"),
	}
	var port, connections, concurrency, ttl, limit int
	for _, number := range []struct {
		name     string
		fallback string
		max      int
		target   *int
	}{
		{"DB_PORT", "5432", 65535, &port},
		{"DB_MAX_CONNECTIONS", "15", 1000, &connections},
		{"WORKER_CONCURRENCY", "4", 100, &concurrency},
		{"STORAGE_URL_TTL_SECONDS", "900", 3600, &ttl},
		{"UPLOAD_MAX_BYTES", "33554432", 32 * 1024 * 1024, &limit},
	} {
		value, err := strconv.Atoi(env(number.name, number.fallback))
		if err != nil || value <= 0 || value > number.max {
			return c, fmt.Errorf("%s must be an integer between 1 and %d", number.name, number.max)
		}
		*number.target = value
	}
	c.DBPort, c.DBMaxConnections = uint16(port), int32(connections)
	c.WorkerConcurrency, c.URLTTL, c.UploadLimit = concurrency, ttl, int64(limit)
	var err error
	c.OSSViaCDN, err = strconv.ParseBool(env("OSS_VIA_CDN", "false"))
	if err != nil {
		return c, errors.New("OSS_VIA_CDN must be a boolean")
	}
	if c.DBSchema != "app" {
		return c, errors.New("DB_SCHEMA must be app")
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
