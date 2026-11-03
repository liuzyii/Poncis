package bootstrap

import (
	"strings"

	"poncis/backend/internal/api"
	"poncis/backend/internal/conf"
	"poncis/backend/internal/data/llm"
	"poncis/backend/internal/data/postgres"
	"poncis/backend/internal/data/storage"
)

// DatabaseOptions supplies the database adapter without exposing the full process configuration.
func DatabaseOptions(c conf.Config) postgres.Options {
	return postgres.Options{
		Host: c.DBHost, Port: c.DBPort, Name: c.DBName, User: c.DBUser, Password: c.DBPassword,
		Schema: c.DBSchema, SSLMode: c.DBSSLMode, MaxConnections: c.PGMaxConnections,
		InitUser: c.InitDBUser, InitPassword: c.InitDBPassword,
	}
}

func StorageOptions(c conf.Config) storage.Config {
	return storage.Config{
		StorageProvider: c.StorageProvider, LocalStorageDir: c.LocalStorageDir,
		ConnectTimeout: c.StorageConnectTimeout,
		LocalReadURL:   strings.TrimSuffix(c.PublicURL, "/") + api.StorageReadPath, SessionSecret: c.SessionSecret,
		OSSRegion: c.OSSRegion, OSSEndpoint: c.OSSEndpoint, OSSBucket: c.OSSBucket,
		OSSKeyID: c.OSSKeyID, OSSKeySecret: c.OSSKeySecret, OSSToken: c.OSSToken,
		OSSCoverStyle: c.CoverStyle,
		StorageDomain: c.StorageDomain, OSSViaCDN: c.OSSViaCDN, CDNKey: c.CDNKey, ProbeKey: c.ProbeKey,
	}
}

func ModelOptions(c conf.Config) llm.Config {
	return llm.Config{LLMBaseURL: c.LLMBaseURL, LLMKey: c.LLMKey, LLMModel: c.LLMModel, AutomationConfigDir: c.AutomationConfigDir, ConnectTimeout: c.LLMConnectTimeout}
}
