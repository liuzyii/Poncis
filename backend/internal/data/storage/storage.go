package storage

import (
	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/delivery"
)

// NewStorage selects one adapter from the environment. Assets contain only paths;
// the configured adapter owns the storage root, bucket and endpoint.
func NewStorage(cfg Config, optional bool) (delivery.ObjectStore, error) {
	provider := cfg.StorageProvider
	if provider == "" {
		provider = "oss"
	}
	switch provider {
	case "local":
		return NewLocal(cfg)
	case "oss":
		configured := cfg.OSSRegion != "" || cfg.OSSEndpoint != "" || cfg.OSSBucket != "" || cfg.OSSKeyID != "" || cfg.OSSKeySecret != ""
		if optional && !configured {
			return nil, nil
		}
		return NewOSS(cfg)
	default:
		return nil, &biz.Error{Code: biz.CodeInvalid, Message: "STORAGE_PROVIDER must be local or oss"}
	}
}
