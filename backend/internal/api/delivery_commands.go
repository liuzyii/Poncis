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
)

type assetResponse struct {
	ID                int64     `json:"id,string"`
	ProjectID         *int64    `json:"project_id,string"`
	TeamID            *int64    `json:"team_id,string"`
	UserID            *int64    `json:"user_id,string"`
	Purpose           string    `json:"purpose"`
	Name              string    `json:"name"`
	DisplayName       string    `json:"display_name"`
	SizeBytes         *int64    `json:"size_bytes"`
	ContentType       *string   `json:"content_type"`
	Width             *int      `json:"width"`
	Height            *int      `json:"height"`
	Checksum          *string   `json:"checksum"`
	Status            string    `json:"status"`
	AccessState       string    `json:"access_state"`
	UnavailableReason *string   `json:"unavailable_reason"`
	Retention         string    `json:"retention"`
	CreatedAt         time.Time `json:"created_at"`
}
type exportResponse struct {
	ID              int64     `json:"id,string"`
	ProjectID       int64     `json:"project_id,string"`
	TargetID        int64     `json:"target_id,string"`
	ScopeFileID     *int64    `json:"scope_file_id,string"`
	Mode            string    `json:"mode"`
	Format          string    `json:"format"`
	Status          string    `json:"status"`
	ArtifactAssetID *int64    `json:"artifact_asset_id,string"`
	CreatedBy       int64     `json:"created_by,string"`
	Error           *string   `json:"error"`
	CreatedAt       time.Time `json:"created_at"`
}

type exportListResponse struct {
	ID              int64     `json:"id,string"`
	ProjectID       int64     `json:"project_id,string"`
	ProjectName     string    `json:"project_name"`
	ProjectSetName  string    `json:"project_set_name"`
	CreatedBy       int64     `json:"created_by,string"`
	CreatedByName   string    `json:"created_by_name"`
	CreatedAt       time.Time `json:"created_at"`
	Mode            string    `json:"mode"`
	Format          string    `json:"format"`
	Status          string    `json:"status"`
	Error           *string   `json:"error"`
	ArtifactAssetID *int64    `json:"artifact_asset_id,string"`
	ArtifactName    *string   `json:"artifact_name"`
	SizeBytes       *int64    `json:"size_bytes"`
	Available       bool      `json:"available"`
}

func exportListDTO(value delivery.ExportListItem) exportListResponse {
	return exportListResponse{ID: value.Task.ID, ProjectID: value.Task.ProjectID,
		ProjectName: value.ProjectName, ProjectSetName: value.ProjectSetName,
		CreatedBy: value.Task.CreatedBy, CreatedByName: value.CreatedByName, CreatedAt: value.Task.CreatedAt,
		Mode: value.Task.Mode, Format: value.Task.Format, Status: value.Task.Status, Error: value.Task.Error,
		ArtifactAssetID: value.Task.ArtifactAssetID, ArtifactName: value.ArtifactName,
		SizeBytes: value.SizeBytes, Available: value.Available}
}

// assetDTO publishes the public asset fields only: the storage path and the operation key stay
// inside the domain.
func assetDTO(value delivery.Asset) assetResponse {
	return assetResponse{
		ID:                value.ID,
		ProjectID:         value.ProjectID,
		TeamID:            value.TeamID,
		UserID:            value.UserID,
		Purpose:           value.Purpose,
		Name:              value.Name,
		DisplayName:       value.DisplayName,
		SizeBytes:         value.SizeBytes,
		ContentType:       value.ContentType,
		Width:             value.Width,
		Height:            value.Height,
		Checksum:          value.Checksum,
		Status:            value.Status,
		AccessState:       value.AccessState,
		UnavailableReason: value.UnavailableReason,
		Retention:         value.Retention,
		CreatedAt:         value.CreatedAt,
	}
}

// exportDTO publishes the public task fields; the frozen snapshot and the request key are not part
// of this answer.
func exportDTO(value delivery.ExportTask) exportResponse {
	return exportResponse{
		ID:              value.ID,
		ProjectID:       value.ProjectID,
		TargetID:        value.TargetID,
		ScopeFileID:     value.ScopeFileID,
		Mode:            value.Mode,
		Format:          value.Format,
		Status:          value.Status,
		ArtifactAssetID: value.ArtifactAssetID,
		CreatedBy:       value.CreatedBy,
		Error:           value.Error,
		CreatedAt:       value.CreatedAt,
	}
}

func (a *API) registerDeliveryDomain(g *gin.RouterGroup) {
	g.POST("/projects/:id/assets", a.respond(201, a.uploadAsset))
	g.GET("/assets/:id", a.respond(200, a.assetDetails))
	g.GET("/assets/:id/access", a.respond(200, a.assetSignedAccess))
	g.POST("/assets/:id/verify", a.respond(200, a.verifyAsset))
	g.PATCH("/assets/:id/access", a.respond(200, a.editAssetAccess))
	g.POST("/projects/:id/exports", a.respond(202, a.createExport))
	g.GET("/projects/:id/exports", a.respond(200, a.listExports))
	g.GET("/exports/:id", a.respond(200, a.exportDetails))
	g.GET("/exports/:id/snapshot", a.respond(200, a.exportSnapshot))
	g.POST("/exports/:id/cancel", a.respond(200, a.cancelExport))
	g.DELETE("/exports/:id", a.respond(204, a.removeExport))
}

// authorizeDeliveryDomain declares the entry policy of the delivery routes. Every route names
// its real resource: an asset is read first because its project, its team or its uploader decides,
// an export is read first because the task names its own chapter. A purely personal asset never
// invents a scope, and only its uploader or an administrator may reach it.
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
		resource, permission = iam.Resource{Kind: iam.ResourceProject, ID: requestID(c.Param("id"))}, iam.EditFile
	case "POST /api/projects/:id/exports":
		resource, permission = iam.Resource{Kind: iam.ResourceProject, ID: requestID(c.Param("id"))}, iam.Export
	case "GET /api/projects/:id/exports":
		resource, permission = iam.Resource{Kind: iam.ResourceProject, ID: requestID(c.Param("id"))}, iam.ReadFile
	case "GET /api/assets/:id", "GET /api/assets/:id/access":
		asset, permission = true, iam.ReadFile
	case "POST /api/assets/:id/verify":
		asset, permission = true, iam.EditFile
	case "PATCH /api/assets/:id/access":
		asset, permission = true, iam.ManageProject
	case "GET /api/exports/:id", "GET /api/exports/:id/snapshot":
		export, permission = true, iam.ReadFile
	case "POST /api/exports/:id/cancel", "DELETE /api/exports/:id":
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
		switch {
		case value.ProjectID != nil:
			switch {
			case route == "POST /api/assets/:id/verify":
				permission = iam.EditFile
			case route == "PATCH /api/assets/:id/access":
				permission = iam.ManageProject
			default:
				permission = iam.ReadFile
			}
			resource = iam.Resource{Kind: iam.ResourceProject, ID: *value.ProjectID}
		case value.TeamID != nil:
			if route == "POST /api/assets/:id/verify" || route == "PATCH /api/assets/:id/access" {
				permission = iam.ManageProject
			} else {
				permission = iam.ReadProject
			}
			resource = iam.Resource{Kind: iam.ResourceTeam, ID: *value.TeamID}
		default:
			// A personal asset has no scope to resolve; only its uploader or an administrator may use it.
			if value.UserID == nil || (*value.UserID != actor.ID && !actor.Admin) {
				return true, &biz.Error{Code: biz.CodeForbidden, Message: "Permission denied"}
			}
			c.Set("deliveryAsset", value)
			return true, nil
		}
		c.Set("deliveryAsset", value)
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
		if part.FormName() == "exclude_file_id" {
			b, err := io.ReadAll(io.LimitReader(part, 32))
			_ = part.Close()
			if err != nil {
				return nil, err
			}
			if !validID(string(b)) {
				return nil, &biz.Error{Code: biz.CodeInvalid, Message: "exclude_file_id 必须是有效的文件 ID"}
			}
			id := requestID(string(b))
			input.ExcludeFileID = &id
			continue
		}
		if part.FormName() != "file" || found || part.FileName() == "" {
			_ = part.Close()
			return nil, &biz.Error{Code: biz.CodeInvalid, Message: "Exactly one file with optional kind and exclude_file_id is supported"}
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
	return assetDTO(value), nil
}

// assetDetails publishes one asset the entry already read.
func (a *API) assetDetails(c *gin.Context) (any, error) {
	return assetDTO(c.MustGet("deliveryAsset").(delivery.Asset)), nil
}

// assetSignedAccess converts the signed URL into an explicit response object.
func (a *API) assetSignedAccess(c *gin.Context) (any, error) {
	signed, err := a.DeliveryAssets.Access(c.Request.Context(), requestID(c.Param("id")), c.Query("variant"))
	if err != nil {
		return nil, err
	}
	return gin.H{"url": signed.URL, "expires_at": signed.ExpiresAt}, nil
}

func (a *API) verifyAsset(c *gin.Context) (any, error) {
	value, err := a.DeliveryAssets.Verify(c.Request.Context(), serverActor(c), requestID(c.Param("id")))
	if err != nil {
		return nil, err
	}
	return assetDTO(value), nil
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
	if in.ScopeFileID != nil {
		if err = requireID(*in.ScopeFileID); err != nil {
			return nil, err
		}
	}
	taskID, err := a.DeliveryExports.Create(c.Request.Context(), serverActor(c), requestID(c.Param("id")), c.GetHeader("Idempotency-Key"), in)
	if err != nil {
		return nil, err
	}
	return gin.H{"task_id": strconv.FormatInt(taskID, 10)}, nil
}

// exportDetails publishes the task the entry already read, with its warning list and file count.
func (a *API) exportDetails(c *gin.Context) (any, error) {
	record := c.MustGet("deliveryExport").(delivery.ExportRecord)
	return gin.H{"task": exportDTO(record.Task), "warnings": record.Snapshot.Warnings, "file_count": len(record.Snapshot.Files)}, nil
}

// exportSnapshot publishes the frozen snapshot with every storage reference removed, so private
// paths never leave the domain. The file list is copied first: clearing a reference must
// never reach the snapshot the repository returned, whose lines are shared but never modified.
func (a *API) exportSnapshot(c *gin.Context) (any, error) {
	record := c.MustGet("deliveryExport").(delivery.ExportRecord)
	snapshot := record.Snapshot
	files := make([]delivery.ExportFile, len(snapshot.Files))
	copy(files, snapshot.Files)
	for i := range files {
		files[i].ObjectRef = nil
	}
	snapshot.Files = files
	snapshot.Output = nil
	return snapshot, nil
}

func (a *API) listExports(c *gin.Context) (any, error) {
	return pageResponse(c, func(page biz.Page) (biz.PageResult[delivery.ExportListItem], error) {
		return a.DeliveryExports.List(c.Request.Context(), delivery.ExportListQuery{
			ProjectID: requestID(c.Param("id")), Page: page,
		})
	}, exportListDTO)
}

func (a *API) removeExport(c *gin.Context) (any, error) {
	return nil, a.DeliveryExports.Remove(c.Request.Context(), serverActor(c), requestID(c.Param("id")))
}

// cancelExport stops one task; its creator, or an administrator, is decided by the domain.
func (a *API) cancelExport(c *gin.Context) (any, error) {
	value, err := a.DeliveryExports.Cancel(c.Request.Context(), serverActor(c), requestID(c.Param("id")))
	if err != nil {
		return nil, err
	}
	return exportDTO(value), nil
}
