package automation

import (
	"context"
	"io"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/delivery"
)

const maxImageBytes = 32 * 1024 * 1024

// ImageReader exposes only reading the captured original needed by model workflows.
type ImageReader interface {
	Open(context.Context, delivery.ObjectRef) (io.ReadCloser, error)
}

// loadImage reads one stored original with the size cap the model contract keeps.
func loadImage(ctx context.Context, store ImageReader, value delivery.Asset) ([]byte, string, error) {
	if store == nil {
		return nil, "", &biz.Error{Code: biz.CodeUnavailable, Message: "Storage not configured"}
	}
	if value.Status != "ready" || value.AccessState != "open" {
		return nil, "", &biz.Error{Code: biz.CodeConflict, Message: "Image is not available"}
	}
	body, err := store.Open(ctx, value.Location)
	if err != nil {
		return nil, "", err
	}
	defer body.Close()
	raw, err := io.ReadAll(io.LimitReader(body, maxImageBytes+1))
	if err != nil {
		return nil, "", err
	}
	if len(raw) > maxImageBytes {
		return nil, "", &biz.Error{Code: biz.CodeInvalid, Message: "Image exceeds the model limit"}
	}
	contentType := "image/jpeg"
	if value.ContentType != nil {
		contentType = *value.ContentType
	}
	return raw, contentType, nil
}

// loadTaskImage resolves the frozen asset of one task and reads it for the model call.
func (s *Service) loadTaskImage(ctx context.Context, task PrefillTask) ([]byte, string, error) {
	value, err := s.repository.Asset(ctx, task.Input.AssetID)
	if err != nil {
		return nil, "", err
	}
	return loadImage(ctx, s.store, value)
}

// loadAnalysisImage resolves the captured asset of one analysis call.
func (s *Service) loadAnalysisImage(ctx context.Context, call AnalysisTask) ([]byte, string, error) {
	value, err := s.repository.Asset(ctx, call.Snapshot.AssetID)
	if err != nil {
		return nil, "", err
	}
	return loadImage(ctx, s.store, value)
}
