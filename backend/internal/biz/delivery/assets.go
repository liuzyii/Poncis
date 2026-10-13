package delivery

import (
	"context"
	"errors"
	"io"
	"strconv"
	"strings"
	"time"

	"poncis/backend/internal/biz"
)

const MaxImageUploadBytes int64 = 16 * 1024 * 1024

type Asset struct {
	ID                int64
	ProjectID         *int64
	TeamID            *int64
	UserID            *int64
	Purpose           string
	Name              string
	DisplayName       string
	Location          ObjectRef
	SizeBytes         *int64
	ContentType       *string
	Width             *int
	Height            *int
	Checksum          *string
	Status            string
	AccessState       string
	Retention         string
	UnavailableReason *string
	CreatedAt         time.Time
	OperationKey      *string
}
type UploadInput struct {
	ProjectID     int64
	ExcludeFileID *int64
	Name          string
	DisplayName   string
	Kind          string
	RequestKey    string
	Checksum      string
	ContentType   string
	Size          int64
	Width         *int
	Height        *int
	Body          io.ReadSeeker
}
type UploadAdmission struct {
	ProjectArchived bool
	FileArchived    bool
	FileKind        string
	NameTaken       bool
	PageCount       int
}
type AssetOptions struct {
	FilePrefix   string
	OutputPrefix string
	CoverStyle   string
	UploadLimit  int64
	URLTTL       time.Duration
}
type AssetReader interface {
	Asset(context.Context, int64) (Asset, error)
}
type AssetWriter interface {
	LockAsset(context.Context, int64) (Asset, error)
	FindUpload(context.Context, int64, string) (Asset, bool, error)
	UploadAdmission(context.Context, UploadInput) (UploadAdmission, error)
	CreateUpload(context.Context, UploadInput, string, string, AssetOptions) (Asset, error)
	StoreAsset(context.Context, Asset) (Asset, error)
	Notify(context.Context, int64, int64, string) error
}
type AssetRepository interface {
	AssetReader
	WithinAssets(context.Context, int64, func(AssetWriter) error) error
	MarkUploadFailed(context.Context, int64) error
}

// AssetStore is the storage capability used by asset uploads, verification and signed reads.
type AssetStore interface {
	Put(context.Context, ObjectRef, io.Reader, PutMetadata) (ObjectMetadata, error)
	Stat(context.Context, ObjectRef) (ObjectMetadata, error)
	SignRead(context.Context, ObjectRef, ReadOptions) (SignedURL, error)
	Check(context.Context) error
}

type AssetService struct {
	repository AssetRepository
	store      AssetStore
	options    AssetOptions
}

func NewAssetService(repository AssetRepository, store AssetStore, options AssetOptions) (*AssetService, error) {
	if repository == nil {
		return nil, errors.New("asset service requires a repository")
	}
	// A missing store is answered per call as unavailable, so assembly can pass an unconfigured port.
	return &AssetService{repository: repository, store: store, options: options}, nil
}

// Get reads one asset; authorization is decided once at the entry.
func (s *AssetService) Get(ctx context.Context, id int64) (Asset, error) {
	return s.repository.Asset(ctx, id)
}

// Access signs a short-lived read URL for one variant of an asset.
func (s *AssetService) Access(ctx context.Context, id int64, variant string) (SignedURL, error) {
	value, err := s.repository.Asset(ctx, id)
	if err != nil {
		return SignedURL{}, err
	}
	if value.AccessState != "open" {
		return SignedURL{}, &biz.Error{Code: biz.CodeForbidden, Message: "Permission denied"}
	}
	if value.Status != "ready" {
		return SignedURL{}, &biz.Error{Code: biz.CodeUnavailable, Message: "Asset is not ready"}
	}
	if s.store == nil {
		return SignedURL{}, &biz.Error{Code: biz.CodeUnavailable, Message: "Storage not configured"}
	}
	options := ReadOptions{TTL: s.options.URLTTL}
	switch variant {
	case "", "original":
	case "cover":
		if value.Purpose != "source_image" {
			return SignedURL{}, &biz.Error{Code: biz.CodeInvalid, Message: "Cover requires an image"}
		}
		options.Style = s.options.CoverStyle
	case "download":
		options.DownloadName = value.Name
	default:
		return SignedURL{}, &biz.Error{Code: biz.CodeInvalid, Message: "Invalid asset variant"}
	}
	if value.Purpose == "export" {
		options.DownloadName = value.Name
	}
	signed, err := s.store.SignRead(ctx, value.Location, options)
	if err != nil {
		return SignedURL{}, &biz.Error{Code: biz.CodeUnavailable, Message: "Storage signing failed", Cause: err}
	}
	return signed, nil
}

// Upload stores one object for a project. The idempotency key is resolved inside the transaction, the
// object itself is moved outside it, and a ready asset is never overwritten or downgraded.
func (s *AssetService) Upload(ctx context.Context, actor biz.Actor, in UploadInput) (Asset, error) {
	// Inspect the offered content before storage configuration and metadata, preserving the
	// entry's validation order. Invalid content never reserves a row or uploads an object.
	if err := inspectUpload(&in); err != nil {
		return Asset{}, err
	}
	if s.store == nil {
		return Asset{}, &biz.Error{Code: biz.CodeUnavailable, Message: "Storage not configured"}
	}
	purpose, err := validateUpload(in, s.options.UploadLimit)
	if err != nil {
		return Asset{}, err
	}
	in.DisplayName = biz.FileDisplayName(in.Name, in.Kind)
	operationKey := strconv.FormatInt(actor.ID, 10) + ":" + in.RequestKey
	value := Asset{}
	err = s.repository.WithinAssets(ctx, actor.ID, func(w AssetWriter) error {
		existing, found, err := w.FindUpload(ctx, in.ProjectID, operationKey)
		if err != nil {
			return err
		}
		if found {
			if existing.Checksum == nil || *existing.Checksum != in.Checksum || existing.Name != in.Name || existing.Purpose != purpose {
				return &biz.Error{Code: biz.CodeConflict, Message: "Upload key was used with different content"}
			}
			value = existing
			if existing.Status == "ready" {
				return nil
			}
			if existing.Status == "archived" {
				return &biz.Error{Code: biz.CodeConflict, Message: "Asset is archived"}
			}
			// A retry of an unfinished upload restarts it as pending.
			next := existing
			next.Status = "pending"
			next.UnavailableReason = nil
			value, err = w.StoreAsset(ctx, next)
			return err
		}
		admission, err := w.UploadAdmission(ctx, in)
		if err != nil {
			return err
		}
		if err := validateUploadAdmission(in, admission); err != nil {
			return err
		}
		value, err = w.CreateUpload(ctx, in, purpose, operationKey, s.options)
		return err
	})
	if err != nil {
		return Asset{}, err
	}
	if value.Status == "ready" {
		return value, nil
	}
	// A retry first verifies the previously uploaded object; it does not overwrite a ready object.
	meta, probe := s.store.Stat(ctx, value.Location)
	switch {
	case probe == nil:
		if meta.Checksum != in.Checksum || meta.Size != in.Size {
			return value, &biz.Error{Code: biz.CodeConflict, Message: "Stored upload differs from pending metadata"}
		}
	case errors.Is(probe, ErrObjectMissing):
		if _, err = in.Body.Seek(0, io.SeekStart); err != nil {
			return value, err
		}
		_, err = s.store.Put(ctx, value.Location, in.Body, PutMetadata{Size: in.Size, ContentType: in.ContentType, Checksum: in.Checksum})
		if err != nil {
			// A ready object is never downgraded; only the still-pending row is marked unavailable.
			// An interrupted request still needs its bounded failure receipt to finish.
			receiptCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			receiptErr := s.repository.MarkUploadFailed(receiptCtx, value.ID)
			cancel()
			return value, &biz.Error{Code: biz.CodeUnavailable, Message: "Storage upload failed; retry with the same key", Cause: errors.Join(err, receiptErr)}
		}
	default:
		return value, &biz.Error{Code: biz.CodeUnavailable, Message: "Unable to verify storage object", Cause: probe}
	}
	err = s.repository.WithinAssets(ctx, actor.ID, func(w AssetWriter) error {
		next, err := w.LockAsset(ctx, value.ID)
		if err != nil {
			return err
		}
		// Another retry may have published this upload while storage was being probed.
		// Keep its completed state and avoid a second completion notification.
		if next.Status == "ready" {
			value = next
			return nil
		}
		if next.Status == "archived" {
			return &biz.Error{Code: biz.CodeConflict, Message: "Asset is archived"}
		}
		next.Status = "ready"
		next.UnavailableReason = nil
		value, err = w.StoreAsset(ctx, next)
		if err != nil {
			return err
		}
		return w.Notify(ctx, in.ProjectID, value.ID, "asset")
	})
	if err != nil {
		return Asset{}, err
	}
	return value, nil
}

func validateUploadAdmission(in UploadInput, admission UploadAdmission) error {
	if admission.ProjectArchived {
		return &biz.Error{Code: biz.CodeConflict, Message: "项目已归档，无法上传文件。"}
	}
	if admission.FileArchived {
		return &biz.Error{Code: biz.CodeConflict, Message: "页面或所属文件夹已归档，无法上传文件。"}
	}
	if in.ExcludeFileID != nil && admission.FileKind != in.Kind {
		return &biz.Error{Code: biz.CodeInvalid, Message: "上传文件类型与页面类型不一致。"}
	}
	if admission.NameTaken {
		return &biz.Error{Code: biz.CodeConflict, Message: "项目中已存在相同真实文件名的页面，请修改本地文件名后重新上传；修改显示名称不会改变真实文件名。"}
	}
	if in.ExcludeFileID == nil && (in.Kind == "image" || in.Kind == "text") && admission.PageCount >= biz.MaxProjectPages {
		return &biz.Error{Code: biz.CodeConflict, Message: "每个项目最多包含 256 个页面，请删除不需要的页面或上传到其他项目。"}
	}
	return nil
}

// Verify re-probes the stored object of one asset and records what it found.
func (s *AssetService) Verify(ctx context.Context, actor biz.Actor, id int64) (Asset, error) {
	if s.store == nil {
		return Asset{}, &biz.Error{Code: biz.CodeUnavailable, Message: "Storage not configured"}
	}
	known, err := s.repository.Asset(ctx, id)
	if err != nil {
		return Asset{}, err
	}
	if known.Status == "archived" {
		return known, &biz.Error{Code: biz.CodeConflict, Message: "Asset is archived"}
	}
	meta, probe := s.store.Stat(ctx, known.Location)
	status := "ready"
	var reason *string
	if errors.Is(probe, ErrObjectMissing) {
		status, reason = "unavailable", new("missing")
	} else if probe != nil {
		status, reason = "registered", new("unverified")
	}
	var value Asset
	err = s.repository.WithinAssets(ctx, actor.ID, func(w AssetWriter) error {
		current, err := w.LockAsset(ctx, id)
		if err != nil {
			return err
		}
		if current.Status == "archived" {
			return &biz.Error{Code: biz.CodeConflict, Message: "Asset is archived"}
		}
		current.Status = status
		current.UnavailableReason = reason
		if probe == nil && meta.Size >= 0 {
			// A nil size keeps the stored one, which is exactly skipping the column.
			current.SizeBytes = new(meta.Size)
		}
		value, err = w.StoreAsset(ctx, current)
		return err
	})
	if err != nil {
		return Asset{}, err
	}
	if probe != nil && !errors.Is(probe, ErrObjectMissing) {
		return value, &biz.Error{Code: biz.CodeUnavailable, Message: "Storage object remains unverified", Cause: probe}
	}
	return value, nil
}

// SetAccess opens or blocks one asset; the entry already decided who may do that.
func (s *AssetService) SetAccess(ctx context.Context, actor biz.Actor, id int64, state string) (Asset, error) {
	if state != "open" && state != "blocked" {
		return Asset{}, &biz.Error{Code: biz.CodeInvalid, Message: "Invalid access state"}
	}
	var value Asset
	err := s.repository.WithinAssets(ctx, actor.ID, func(w AssetWriter) error {
		current, err := w.LockAsset(ctx, id)
		if err != nil {
			return err
		}
		current.AccessState = state
		value, err = w.StoreAsset(ctx, current)
		return err
	})
	if err != nil {
		return Asset{}, err
	}
	return value, nil
}

func (s *AssetService) Check(ctx context.Context) error {
	if s.store == nil {
		return &biz.Error{Code: biz.CodeUnavailable, Message: "Storage not configured"}
	}
	return s.store.Check(ctx)
}

// validateUpload checks the offered upload and reports the purpose its kind maps to. The name rule is
// the same node-name rule the editing tree uses, restated here without depending on it.
func validateUpload(in UploadInput, limit int64) (string, error) {
	if in.ExcludeFileID != nil && *in.ExcludeFileID <= 0 {
		return "", &biz.Error{Code: biz.CodeInvalid, Message: "exclude_file_id 必须是有效的文件 ID"}
	}
	if strings.TrimSpace(in.Name) == "" || len(in.Name) > 255 || in.Name == "." || in.Name == ".." || strings.ContainsAny(in.Name, "/\\\x00\r\n") {
		return "", &biz.Error{Code: biz.CodeInvalid, Message: "Invalid file name"}
	}
	if in.RequestKey == "" || len(in.RequestKey) > 200 {
		return "", &biz.Error{Code: biz.CodeInvalid, Message: "Idempotency-Key required (maximum 200 bytes)"}
	}
	if in.Size < 1 || in.Size > limit {
		return "", &biz.Error{Code: biz.CodeInvalid, Message: "Invalid upload size"}
	}
	switch in.Kind {
	case "image":
		return "source_image", nil
	case "text":
		return "source_text", nil
	case "attachment":
		return "attachment", nil
	}
	return "", &biz.Error{Code: biz.CodeInvalid, Message: "Upload kind must be image, text or attachment"}
}

// availableImage reports whether one asset can be read as a source image right now.
func availableImage(value Asset) error {
	if value.Status != "ready" || value.AccessState != "open" || value.Purpose != "source_image" {
		return &biz.Error{Code: biz.CodeConflict, Message: "Image is not available"}
	}
	return nil
}
