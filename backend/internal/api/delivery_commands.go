package api

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/delivery"
	"poncis/backend/internal/biz/iam"
	"poncis/backend/internal/biz/tasks"
)

type assetResponse struct {
	ID          int64   `json:"id,string"`
	ProjectID   int64   `json:"project_id,string"`
	Purpose     string  `json:"purpose"`
	Name        string  `json:"name"`
	SizeBytes   *int64  `json:"size_bytes"`
	ContentType *string `json:"content_type"`
	Checksum    *string `json:"checksum"`
	Status      string  `json:"status"`
	AccessState string  `json:"access_state"`
}
type exportResponse struct {
	taskResponseMeta
	ScopePageID     *int64 `json:"scope_page_id,string"`
	Mode            string `json:"mode"`
	Format          string `json:"format"`
	ArtifactAssetID *int64 `json:"artifact_asset_id,string"`
	CreatedBy       int64  `json:"created_by,string"`
}

type exportListResponse struct {
	ID              int64      `json:"id,string"`
	ProjectID       int64      `json:"project_id,string"`
	ProjectName     string     `json:"project_name"`
	ProjectSetName  string     `json:"project_set_name"`
	CreatedBy       int64      `json:"created_by,string"`
	CreatedByName   string     `json:"created_by_name"`
	QueuedAt        time.Time  `json:"queued_at"`
	StartedAt       *time.Time `json:"started_at"`
	FinishedAt      *time.Time `json:"finished_at"`
	Mode            string     `json:"mode"`
	Format          string     `json:"format"`
	Status          string     `json:"status"`
	ArtifactAssetID *int64     `json:"artifact_asset_id,string"`
	ArtifactName    *string    `json:"artifact_name"`
	SizeBytes       *int64     `json:"size_bytes"`
	Available       bool       `json:"available"`
	RetryCount      int        `json:"retry_count"`
	StorageBytes    int64      `json:"storage_bytes"`
}

func exportListDTO(value delivery.ExportListItem) exportListResponse {
	return exportListResponse{ID: value.Task.ID, ProjectID: value.Task.ProjectID,
		ProjectName: value.ProjectName, ProjectSetName: value.ProjectSetName,
		CreatedBy: value.Task.InitiatedBy, CreatedByName: value.CreatedByName, QueuedAt: value.Task.QueuedAt, StartedAt: value.Task.StartedAt, FinishedAt: value.Task.FinishedAt,
		Mode: value.Task.Mode, Format: value.Task.Format, Status: value.Task.Status,
		ArtifactAssetID: value.Task.ArtifactAssetID, ArtifactName: value.ArtifactName,
		SizeBytes: value.SizeBytes, Available: value.Available, RetryCount: value.Task.RetryCount, StorageBytes: value.Task.StorageBytes}
}

// assetDTO publishes the public asset fields only: the storage path and the operation key stay
// inside the domain.
func assetDTO(value delivery.Asset) assetResponse {
	return assetResponse{
		ID:          value.ID,
		ProjectID:   value.ProjectID,
		Purpose:     value.Purpose,
		Name:        value.Name,
		SizeBytes:   value.SizeBytes,
		ContentType: value.ContentType,
		Checksum:    value.Checksum,
		Status:      value.Status,
		AccessState: value.AccessState,
	}
}

// exportDTO publishes the public task fields; the frozen snapshot and the request key are not part
// of this answer.
func exportDTO(value delivery.ExportTask) exportResponse {
	return exportResponse{
		taskResponseMeta: publicTaskMeta(value.Metadata()),
		ScopePageID:      value.ScopePageID,
		Mode:             value.Mode,
		Format:           value.Format,
		ArtifactAssetID:  value.ArtifactAssetID,
		CreatedBy:        value.InitiatedBy,
	}
}

func (a *API) registerDeliveryDomain(g *gin.RouterGroup) {
	g.POST("/projects/:id/assets", a.respond(201, a.uploadAsset))
	g.GET("/assets/:id/access", a.respond(200, a.assetSignedAccess))
	g.PATCH("/assets/:id/access", a.respond(200, a.editAssetAccess))
	g.POST("/projects/:id/exports", a.respond(202, a.createExport))
	g.GET("/projects/:id/exports", a.respond(200, a.listExports))
	g.POST("/exports/:id/cancel", a.respond(200, a.cancelExport))
	g.POST("/exports/:id/retry", a.respond(202, a.retryExport))
	g.DELETE("/exports/:id", a.respond(204, a.removeExport))
}

// authorizeDeliveryDomain declares the entry policy of the delivery routes. Every route names
// its real resource: an asset belongs to exactly one project, and an export names its own
// chapter, so the project is resolved before the shared capability check runs.
func (a *API) authorizeDeliveryDomain(c *gin.Context) (bool, error) {
	route := c.Request.Method + " " + c.FullPath()
	ctx := c.Request.Context()
	actor := serverActor(c)
	resource := iam.Resource{}
	permission := ""
	asset := false
	export := false
	switch route {
	case "POST /api/projects/:id/assets":
		resource, permission = iam.Resource{Kind: iam.ResourceProject, ID: requestID(c.Param("id"))}, iam.EditPage
	case "POST /api/projects/:id/exports":
		resource, permission = iam.Resource{Kind: iam.ResourceProject, ID: requestID(c.Param("id"))}, iam.Export
	case "GET /api/projects/:id/exports":
		resource, permission = iam.Resource{Kind: iam.ResourceProject, ID: requestID(c.Param("id"))}, iam.ReadPage
	case "GET /api/assets/:id/access":
		asset, permission = true, iam.ReadPage
	case "PATCH /api/assets/:id/access":
		asset, permission = true, iam.ManageProject
	case "POST /api/exports/:id/cancel", "POST /api/exports/:id/retry", "DELETE /api/exports/:id":
		export, permission = true, iam.Export
	default:
		return false, nil
	}
	if export {
		record, err := a.DeliveryExports.Get(ctx, requestID(c.Param("id")))
		if err != nil {
			return true, err
		}
		scope, err := a.Access.Resolve(ctx, iam.Resource{Kind: iam.ResourceProject, ID: record.Task.ProjectID})
		if err != nil {
			return true, err
		}
		if err = a.Access.Authorize(ctx, actor, scope, permission); err != nil {
			return true, err
		}
		c.Set("deliveryExport", record)
		return true, nil
	}
	if asset {
		value, err := a.DeliveryAssets.Get(ctx, requestID(c.Param("id")))
		if err != nil {
			return true, err
		}
		resource = iam.Resource{Kind: iam.ResourceProject, ID: value.ProjectID}
	}
	scope, err := a.Access.Resolve(ctx, resource)
	if err != nil {
		return true, err
	}
	return true, a.Access.Authorize(ctx, actor, scope, permission)
}

// uploadAsset streams one multipart upload into a temporary file, hashes it, reads its real content
// type, and passes the buffered content to delivery for validation. The object itself is moved
// outside any HTTP transaction.
func (a *API) uploadAsset(c *gin.Context) (any, error) {
	if c.ContentType() != "multipart/form-data" {
		return nil, &biz.Error{Code: biz.CodeInvalid, Message: "Multipart upload required"}
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, a.Config.UploadLimit+1024*1024)
	reader, err := c.Request.MultipartReader()
	if err != nil {
		return nil, &biz.Error{Code: biz.CodeInvalid, Message: "Invalid multipart upload"}
	}
	input := delivery.UploadInput{ProjectID: requestID(c.Param("id")), Kind: "image", RequestKey: c.GetHeader("Idempotency-Key")}
	file, err := os.CreateTemp("", "poncis-upload-*")
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close(); _ = os.Remove(file.Name()) }()
	found := false
	for {
		part, err := reader.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, &biz.Error{Code: biz.CodeInvalid, Message: "Invalid multipart body"}
		}
		if part.FormName() == "kind" {
			b, err := io.ReadAll(io.LimitReader(part, 32))
			if err != nil {
				return nil, err
			}
			input.Kind = string(b)
			_ = part.Close()
			continue
		}
		if part.FormName() == "exclude_page_id" {
			b, err := io.ReadAll(io.LimitReader(part, 32))
			_ = part.Close()
			if err != nil {
				return nil, err
			}
			if !validID(string(b)) {
				return nil, &biz.Error{Code: biz.CodeInvalid, Message: "exclude_page_id 必须是有效的页面 ID"}
			}
			id := requestID(string(b))
			input.ExcludePageID = &id
			continue
		}
		if part.FormName() != "file" || found || part.FileName() == "" {
			_ = part.Close()
			return nil, &biz.Error{Code: biz.CodeInvalid, Message: "Exactly one file with optional kind and exclude_page_id is supported"}
		}
		found = true
		input.Name = part.FileName()
		hash := sha256.New()
		input.Size, err = io.Copy(io.MultiWriter(file, hash), io.LimitReader(part, a.Config.UploadLimit+1))
		_ = part.Close()
		if err != nil {
			return nil, &biz.Error{Code: biz.CodeInvalid, Message: "Upload interrupted"}
		}
		if input.Size > a.Config.UploadLimit {
			return nil, &biz.Error{Code: biz.CodeInvalid, Message: "Upload exceeds size limit"}
		}
		input.Checksum = hex.EncodeToString(hash.Sum(nil))
	}
	if !found {
		return nil, &biz.Error{Code: biz.CodeInvalid, Message: "file is required"}
	}
	if _, err = file.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	head := make([]byte, 512)
	n, err := file.Read(head)
	if err != nil && err != io.EOF {
		return nil, err
	}
	input.ContentType = http.DetectContentType(head[:n])
	input.Body = file
	value, err := a.DeliveryAssets.Upload(c.Request.Context(), serverActor(c), input)
	if err != nil {
		return nil, err
	}
	// The browser only needs the new identity to bind it to a page; the asset record is read through
	// its signed access route.
	return gin.H{"id": strconv.FormatInt(value.ID, 10)}, nil
}

// assetSignedAccess converts the signed URL into an explicit response object.
func (a *API) assetSignedAccess(c *gin.Context) (any, error) {
	signed, err := a.DeliveryAssets.Access(c.Request.Context(), requestID(c.Param("id")), c.Query("variant"))
	if err != nil {
		return nil, err
	}
	return gin.H{"url": signed.URL, "expires_at": signed.ExpiresAt}, nil
}

// editAssetAccess opens or blocks one asset.
func (a *API) editAssetAccess(c *gin.Context) (any, error) {
	in, err := decode[struct {
		State string `json:"access_state"`
	}](c)
	if err != nil {
		return nil, err
	}
	value, err := a.DeliveryAssets.SetAccess(c.Request.Context(), serverActor(c), requestID(c.Param("id")), in.State)
	if err != nil {
		return nil, err
	}
	return assetDTO(value), nil
}

// createExport accepts one export request and answers with its task identifier.
func (a *API) createExport(c *gin.Context) (any, error) {
	in, err := decode[delivery.ExportInput](c)
	if err != nil {
		return nil, err
	}
	if in.ScopePageID != nil {
		if err = requireID(*in.ScopePageID); err != nil {
			return nil, err
		}
	}
	taskID, err := a.DeliveryExports.Create(c.Request.Context(), serverActor(c), requestID(c.Param("id")), in)
	if err != nil {
		return nil, err
	}
	return gin.H{"task_id": strconv.FormatInt(taskID, 10)}, nil
}

func (a *API) listExports(c *gin.Context) (any, error) {
	return pageResponse(c, func(page biz.Page) (biz.PageResult[delivery.ExportListItem], error) {
		return a.DeliveryExports.List(c.Request.Context(), delivery.ExportListQuery{
			ProjectID: requestID(c.Param("id")), Page: page,
		})
	}, exportListDTO)
}

func (a *API) removeExport(c *gin.Context) (any, error) {
	value := c.MustGet("deliveryExport").(delivery.ExportRecord)
	return nil, a.Tasks.DeleteTyped(c.Request.Context(), tasks.Access{Actor: serverActor(c), Projects: map[int64]tasks.Permissions{value.Task.ProjectID: {Read: true}}}, tasks.KindExport, value.Task.ID)
}

// cancelExport stops one task; its creator, or an administrator, is decided by the domain.
func (a *API) cancelExport(c *gin.Context) (any, error) {
	value, err := a.DeliveryExports.Cancel(c.Request.Context(), serverActor(c), requestID(c.Param("id")))
	if err != nil {
		return nil, err
	}
	return exportDTO(value), nil
}

// A retry always uses the failed task's frozen input; current edits belong to a new export.
func (a *API) retryExport(c *gin.Context) (any, error) {
	value, err := a.DeliveryExports.Retry(c.Request.Context(), serverActor(c), requestID(c.Param("id")))
	if err != nil {
		return nil, err
	}
	return exportDTO(value), nil
}
