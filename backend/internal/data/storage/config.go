package storage

import (
	"time"
)

// Config contains only the transport settings needed by object-store adapters.
type Config struct {
	StorageProvider string
	LocalStorageDir string
	PublicURL       string
	SessionSecret   string
	OSSRegion       string
	OSSEndpoint     string
	OSSBucket       string
	OSSKeyID        string
	OSSKeySecret    string
	OSSToken        string
	OSSCoverStyle   string
	StorageDomain   string
	CDNKey          string
	ProbeKey        string
	OSSViaCDN       bool
	ConnectTimeout  time.Duration
}
