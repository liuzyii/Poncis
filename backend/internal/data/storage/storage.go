package storage

import (
	"context"
	"io"
	"net/http"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/delivery"
)

// Storage dispatches by the persisted location, so switching new uploads to local storage does not
// rewrite, copy, or lose existing OSS object references.
type Storage struct {
	Local    *LocalStore
	OSS      delivery.ObjectStore
	provider string
}

// NewStorage builds the adapter the configuration asks for. With optional set, an unconfigured OSS
// provider answers with no store at all, and the assembly layer decides what an unavailable port is.
func NewStorage(cfg Config, optional bool) (delivery.ObjectStore, error) {
	s := &Storage{provider: cfg.StorageProvider}
	if s.provider == "" {
		s.provider = "oss"
	}
	if s.provider != "oss" && s.provider != "local" {
		return nil, &biz.Error{Code: biz.CodeInvalid, Message: "STORAGE_PROVIDER must be local or oss"}
	}
	configured := cfg.OSSRegion != "" || cfg.OSSEndpoint != "" || cfg.OSSBucket != "" || cfg.OSSKeyID != "" || cfg.OSSKeySecret != ""
	if s.provider == "oss" && optional && !configured {
		return nil, nil
	}
	if s.provider == "local" || cfg.LocalStorageDir != "" {
		local, err := NewLocal(cfg)
		if err != nil {
			return nil, err
		}
		s.Local = local
	}
	if configured || (s.provider == "oss" && !optional) {
		oss, err := NewOSS(cfg)
		if err != nil {
			return nil, err
		}
		s.OSS = oss
	}
	return s, nil
}

// object picks the adapter that owns this persisted location.
func (s *Storage) object(ref delivery.ObjectRef) (delivery.ObjectStore, error) {
	if ref.Region == localLocation && ref.Bucket == localLocation {
		if s.Local != nil {
			return s.Local, nil
		}
	} else if s.OSS != nil {
		return s.OSS, nil
	}
	return nil, &biz.Error{Code: biz.CodeUnavailable, Message: "Object storage location is not configured"}
}

func (s *Storage) Put(ctx context.Context, ref delivery.ObjectRef, body io.Reader, meta delivery.PutMetadata) (delivery.ObjectMetadata, error) {
	store, err := s.object(ref)
	if err != nil {
		return delivery.ObjectMetadata{}, err
	}
	return store.Put(ctx, ref, body, meta)
}

func (s *Storage) Open(ctx context.Context, ref delivery.ObjectRef) (io.ReadCloser, error) {
	store, err := s.object(ref)
	if err != nil {
		return nil, err
	}
	return store.Open(ctx, ref)
}

func (s *Storage) Stat(ctx context.Context, ref delivery.ObjectRef) (delivery.ObjectMetadata, error) {
	store, err := s.object(ref)
	if err != nil {
		return delivery.ObjectMetadata{}, err
	}
	return store.Stat(ctx, ref)
}

func (s *Storage) SignRead(ctx context.Context, ref delivery.ObjectRef, options delivery.ReadOptions) (delivery.SignedURL, error) {
	store, err := s.object(ref)
	if err != nil {
		return delivery.SignedURL{}, err
	}
	return store.SignRead(ctx, ref, options)
}

func (s *Storage) Delete(ctx context.Context, ref delivery.ObjectRef) error {
	store, err := s.object(ref)
	if err != nil {
		return err
	}
	return store.Delete(ctx, ref)
}

func (s *Storage) Check(ctx context.Context) error {
	if s.provider == "local" && s.Local != nil {
		return s.Local.Check(ctx)
	}
	if s.OSS != nil {
		return s.OSS.Check(ctx)
	}
	return &biz.Error{Code: biz.CodeUnavailable, Message: "Storage not configured"}
}

// ServeHTTP serves the signed local read endpoint through the standard HTTP adapter.
func (s *Storage) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if s.Local == nil {
		http.NotFound(w, r)
		return
	}
	s.Local.ServeHTTP(w, r)
}
