package editing

import (
	"context"

	"poncis/backend/internal/biz"
)

// PageAssetReplacement attaches the current image or uploaded text original to a page.
type PageAssetReplacement struct {
	PageID  int64
	AssetID int64
}

// ReplaceAsset points one page at a new ready source asset without touching its entries,
// translations, proofs or history identities. Projects only allow images and text pages.
func (s *DocumentService) ReplaceAsset(ctx context.Context, actor biz.Actor, in PageAssetReplacement) (Page, error) {
	if in.PageID <= 0 || in.AssetID <= 0 {
		return Page{}, &biz.Error{Code: biz.CodeInvalid, Message: "page_id and asset_id are required"}
	}
	var stored Page
	err := s.repository.WithinDocument(ctx, actor.ID, func(w DocumentWriter) error {
		state, err := w.LockPageState(ctx, in.PageID)
		if err != nil {
			return err
		}
		if err = state.Writable(); err != nil {
			return err
		}
		var purpose string
		switch state.Page.Kind {
		case "image":
			purpose = "source_image"
		case "text":
			purpose = "source_text"
		default:
			return &biz.Error{Code: biz.CodeInvalid, Message: "Page kind must be image or text"}
		}
		asset, err := w.Asset(ctx, state.Page.ProjectID, in.AssetID)
		if err != nil {
			return err
		}
		if asset.Status != "ready" || asset.AccessState != "open" || asset.Purpose != purpose {
			return &biz.Error{Code: biz.CodeInvalid, Message: "Asset must be a ready and accessible source file for this page"}
		}
		value, err := w.ReplacePageAsset(ctx, state, asset)
		if err != nil {
			return err
		}
		if err = w.Notify(ctx, value.ProjectID, value.ID, "page"); err != nil {
			return err
		}
		stored = value
		return nil
	})
	if err != nil {
		return Page{}, err
	}
	return stored, nil
}
