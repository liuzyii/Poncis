package api

import (
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"poncis/backend/internal/biz/editing"
	"poncis/backend/internal/biz/iam"
)

type fileResponse struct {
	ID              int64  `json:"id,string"`
	ProjectID       int64  `json:"project_id,string"`
	ParentID        *int64 `json:"parent_id,string"`
	Name            string `json:"name"`
	DisplayName     string `json:"display_name"`
	Kind            string `json:"kind"`
	OrderKey        int64  `json:"order_key"`
	ActiveVersionID *int64 `json:"active_version_id,string"`
	Archived        bool   `json:"archived"`
	Version         int64  `json:"version"`
}
type versionResponse struct {
	ID                int64      `json:"id,string"`
	FileID            int64      `json:"file_id,string"`
	VersionNo         int        `json:"version_no"`
	PreviousVersionID *int64     `json:"previous_version_id,string"`
	AssetID           *int64     `json:"asset_id,string"`
	SourceSetVersion  int64      `json:"source_set_version"`
	NoText            bool       `json:"no_text"`
	CreatedAt         *time.Time `json:"created_at"`
}
type commentResponse struct {
	ID        int64     `json:"id,string"`
	SourceID  int64     `json:"source_id,string"`
	TargetID  *int64    `json:"target_id,string"`
	Content   string    `json:"content"`
	UserID    *int64    `json:"user_id,string"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	Version   int64     `json:"version"`
}
type fileDetailsResponse struct {
	File     fileResponse      `json:"file"`
	Versions []versionResponse `json:"versions"`
	Sources  []sourceResponse  `json:"sources"`
}
type versionDetailsResponse struct {
	Version versionResponse  `json:"version"`
	Sources []sourceResponse `json:"sources"`
}
type clearSourcesResponse struct {
	RemovedIDs       []string `json:"removed_ids"`
	SourceSetVersion int64    `json:"source_set_version"`
}
type progressResponse struct {
	RequiredCount           int `json:"required_count"`
	TranslatedCount         int `json:"translated_count"`
	SelectedCount           int `json:"selected_count"`
	PendingRecognitionCount int `json:"pending_recognition_count"`
}

// fileDTO publishes the public node fields, including both filename and display label.
func fileDTO(value editing.File) fileResponse {
	return fileResponse{
		ID:              value.ID,
		ProjectID:       value.ProjectID,
		ParentID:        value.ParentID,
		Name:            value.Name,
		DisplayName:     value.DisplayName,
		Kind:            value.Kind,
		OrderKey:        value.OrderKey,
		ActiveVersionID: value.ActiveVersionID,
		Archived:        value.Archived,
		Version:         value.Version,
	}
}

// versionDTO publishes the eight public page fields; the chapter is not repeated here.
func versionDTO(value editing.FileVersion) versionResponse {
	return versionResponse{
		ID:                value.ID,
		FileID:            value.FileID,
		VersionNo:         value.VersionNo,
		PreviousVersionID: value.PreviousVersionID,
		AssetID:           value.AssetID,
		SourceSetVersion:  value.SourceSetVersion,
		NoText:            value.NoText,
		CreatedAt:         value.CreatedAt,
	}
}

// commentDTO publishes the eight public note fields; the chapter is not repeated here.
func commentDTO(value editing.Comment) commentResponse {
	return commentResponse{
		ID:        value.ID,
		SourceID:  value.SourceID,
		TargetID:  value.TargetID,
		Content:   value.Content,
		UserID:    value.UserID,
		CreatedAt: value.CreatedAt,
		UpdatedAt: value.UpdatedAt,
		Version:   value.Version,
	}
}

func (a *API) registerDocuments(g *gin.RouterGroup) {
	g.GET("/projects/:id/progress", a.respond(200, a.editingProgress))
	g.GET("/projects/:id/files", a.respond(200, a.listDocumentFiles))
	g.POST("/projects/:id/files", a.respond(201, a.createDocumentFile))
	g.GET("/files/:id", a.respond(200, a.documentFileDetails))
	g.PATCH("/files/:id", a.respond(200, a.editDocumentFile))
	g.PUT("/files/:id/image", a.respond(200, a.replaceDocumentImage))
	g.DELETE("/files/:id", a.respond(204, a.deleteDocumentFile))
	g.POST("/files/:id/versions", a.respond(201, a.createDocumentVersion))
	g.PUT("/files/:id/active-version", a.respond(200, a.activateDocumentVersion))
	g.GET("/file-versions/:id", a.respond(200, a.documentVersionDetails))
	g.PUT("/file-versions/:id/no-text", a.respond(200, a.documentNoText))
	g.POST("/file-versions/:id/sources", a.respond(201, a.addDocumentSource))
	g.POST("/file-versions/:id/clear-sources", a.respond(200, a.clearDocumentSources))
	g.GET("/sources/:id/comments", a.respond(200, a.listSourceComments))
	g.POST("/sources/:id/comments", a.respond(201, a.addSourceComment))
	g.PATCH("/comments/:id", a.respond(200, a.editSourceComment))
	g.DELETE("/comments/:id", a.respond(204, a.editSourceComment))
}

// editingProgress counts one target's required lines, optionally inside one file of the chapter.
func (a *API) editingProgress(c *gin.Context) (any, error) {
	targetID := requestID(c.Query("target_id"))
	if err := requireID(targetID); err != nil {
		return nil, err
	}
	query := editing.ProgressQuery{ProjectID: requestID(c.Param("id")), TargetID: targetID}
	if scope := requestID(c.Query("scope_file_id")); scope != 0 {
		query.FileID = &scope
	}
	progress, err := a.Documents.Progress(c.Request.Context(), query)
	if err != nil {
		return nil, err
	}
	return progressResponse{
		RequiredCount:           progress.RequiredCount,
		TranslatedCount:         progress.TranslatedCount,
		SelectedCount:           progress.SelectedCount,
		PendingRecognitionCount: progress.PendingRecognitionCount,
	}, nil
}

// listDocumentFiles publishes the chapter's nodes.
func (a *API) listDocumentFiles(c *gin.Context) (any, error) {
	values, err := a.Documents.Files(c.Request.Context(), requestID(c.Param("id")))
	if err != nil {
		return nil, err
	}
	return mapItems(values, fileDTO), nil
}

// createDocumentFile adds one node to the chapter.
func (a *API) createDocumentFile(c *gin.Context) (any, error) {
	in, err := decode[struct {
		Name     string `json:"name"`
		Kind     string `json:"kind"`
		OrderKey *int64 `json:"order_key"`
	}](c)
	if err != nil {
		return nil, err
	}
	draft := editing.FileDraft{ProjectID: requestID(c.Param("id")), Name: in.Name, Kind: in.Kind}
	if in.OrderKey != nil {
		draft.OrderKey = *in.OrderKey
	}
	file, err := a.Documents.CreateFile(c.Request.Context(), serverActor(c), draft)
	if err != nil {
		return nil, err
	}
	return fileDTO(file), nil
}

// documentFileDetails publishes the node with its versions and the live lines of its current page.
func (a *API) documentFileDetails(c *gin.Context) (any, error) {
	details, err := a.Documents.FileDetails(c.Request.Context(), requestID(c.Param("id")))
	if err != nil {
		return nil, err
	}
	versions := mapItems(details.Versions, versionDTO)
	sources := mapItems(details.Sources, sourceDTO)
	return fileDetailsResponse{File: fileDTO(details.File), Versions: versions, Sources: sources}, nil
}

// editDocumentFile merges the offered node fields.
func (a *API) editDocumentFile(c *gin.Context) (any, error) {
	in, err := decode[struct {
		ExpectedVersion *int64  `json:"expected_version"`
		DisplayName     *string `json:"display_name"`
		OrderKey        *int64  `json:"order_key"`
	}](c)
	if err != nil {
		return nil, err
	}
	expected, err := requiredVersion(in.ExpectedVersion, false)
	if err != nil {
		return nil, err
	}
	file, err := a.Documents.EditFile(c.Request.Context(), serverActor(c), editing.FileEdit{
		ID:              requestID(c.Param("id")),
		ExpectedVersion: expected,
		DisplayName:     in.DisplayName,
		OrderKey:        in.OrderKey,
	})
	if err != nil {
		return nil, err
	}
	return fileDTO(file), nil
}

// deleteDocumentFile uses the displayed file revision; no body or archival fallback is accepted.
func (a *API) deleteDocumentFile(c *gin.Context) (any, error) {
	expected, err := strconv.ParseInt(c.Query("expected_version"), 10, 64)
	if err != nil || expected < 1 {
		return nil, invalid("expected_version is required")
	}
	return nil, a.Documents.DeleteFile(c.Request.Context(), serverActor(c), editing.FileDelete{
		ID: requestID(c.Param("id")), ExpectedVersion: expected,
	})
}

// createDocumentVersion opens a new page of one file.
func (a *API) createDocumentVersion(c *gin.Context) (any, error) {
	in, err := decode[struct {
		AssetID         *int64 `json:"asset_id,string"`
		ExpectedVersion *int64 `json:"expected_version"`
	}](c)
	if err != nil {
		return nil, err
	}
	expected, err := requiredVersion(in.ExpectedVersion, false)
	if err != nil {
		return nil, err
	}
	if in.AssetID != nil {
		if err = requireID(*in.AssetID); err != nil {
			return nil, err
		}
	}
	version, err := a.Documents.NewVersion(c.Request.Context(), serverActor(c), editing.VersionDraft{
		FileID:          requestID(c.Param("id")),
		AssetID:         in.AssetID,
		ExpectedVersion: expected,
	})
	if err != nil {
		return nil, err
	}
	return versionDTO(version), nil
}

func (a *API) replaceDocumentImage(c *gin.Context) (any, error) {
	in, err := decode[struct {
		AssetID         int64  `json:"asset_id,string"`
		ExpectedVersion *int64 `json:"expected_version"`
	}](c)
	if err != nil {
		return nil, err
	}
	if err = requireID(in.AssetID); err != nil {
		return nil, err
	}
	expected, err := requiredVersion(in.ExpectedVersion, false)
	if err != nil {
		return nil, err
	}
	version, err := a.Documents.ReplaceImage(c.Request.Context(), serverActor(c), editing.ImageReplacement{
		FileID: requestID(c.Param("id")), AssetID: in.AssetID, ExpectedVersion: expected,
	})
	if err != nil {
		return nil, err
	}
	return versionDTO(version), nil
}

// activateDocumentVersion makes one existing page of a file its active one.
func (a *API) activateDocumentVersion(c *gin.Context) (any, error) {
	in, err := decode[struct {
		VersionID       int64  `json:"version_id,string"`
		ExpectedVersion *int64 `json:"expected_version"`
	}](c)
	if err != nil {
		return nil, err
	}
	if err = requireID(in.VersionID); err != nil {
		return nil, err
	}
	expected, err := requiredVersion(in.ExpectedVersion, false)
	if err != nil {
		return nil, err
	}
	file, err := a.Documents.Activate(c.Request.Context(), serverActor(c), editing.Activation{
		FileID:          requestID(c.Param("id")),
		VersionID:       in.VersionID,
		ExpectedVersion: expected,
	})
	if err != nil {
		return nil, err
	}
	return fileDTO(file), nil
}

// documentVersionDetails publishes one historical page with all of its lines.
func (a *API) documentVersionDetails(c *gin.Context) (any, error) {
	details, err := a.Documents.VersionDetails(c.Request.Context(), requestID(c.Param("id")))
	if err != nil {
		return nil, err
	}
	sources := mapItems(details.Sources, sourceDTO)
	return versionDetailsResponse{Version: versionDTO(details.Version), Sources: sources}, nil
}

// documentNoText keeps the compatible page flag; the expected version is the source-set version.
func (a *API) documentNoText(c *gin.Context) (any, error) {
	in, err := decode[struct {
		NoText          bool   `json:"no_text"`
		ExpectedVersion *int64 `json:"expected_version"`
	}](c)
	if err != nil {
		return nil, err
	}
	expected, err := requiredVersion(in.ExpectedVersion, false)
	if err != nil {
		return nil, err
	}
	version, err := a.Documents.SetNoText(c.Request.Context(), serverActor(c), editing.NoTextCommand{
		VersionID:       requestID(c.Param("id")),
		NoText:          in.NoText,
		ExpectedVersion: expected,
	})
	if err != nil {
		return nil, err
	}
	return versionDTO(version), nil
}

// addDocumentSource adds one original line to the page named by the path.
func (a *API) addDocumentSource(c *gin.Context) (any, error) {
	in, err := decode[struct {
		Content        string   `json:"content"`
		OrderKey       int64    `json:"order_key"`
		X              *float64 `json:"x"`
		Y              *float64 `json:"y"`
		PositionType   *string  `json:"position_type"`
		LineBreakAfter *bool    `json:"line_break_after"`
		Requirement    *string  `json:"requirement"`
	}](c)
	if err != nil {
		return nil, err
	}
	value := editing.Source{
		OrderKey:       in.OrderKey,
		Content:        in.Content,
		X:              in.X,
		Y:              in.Y,
		PositionType:   in.PositionType,
		LineBreakAfter: in.LineBreakAfter,
	}
	if in.Requirement != nil {
		value.Requirement = *in.Requirement
	}
	source, err := a.Documents.AddSource(c.Request.Context(), serverActor(c), editing.SourceDraft{
		VersionID: requestID(c.Param("id")),
		Source:    value,
	})
	if err != nil {
		return nil, err
	}
	return sourceDTO(source), nil
}

func (a *API) clearDocumentSources(c *gin.Context) (any, error) {
	in, err := decode[struct {
		ExpectedVersion *int64 `json:"expected_version"`
		Sources         []struct {
			ID              int64  `json:"id,string"`
			ExpectedVersion *int64 `json:"expected_version"`
		} `json:"sources"`
	}](c)
	if err != nil {
		return nil, err
	}
	expected, err := requiredVersion(in.ExpectedVersion, false)
	if err != nil {
		return nil, err
	}
	if in.Sources == nil {
		return nil, invalid("sources is required")
	}
	command := editing.ClearSourcesCommand{VersionID: requestID(c.Param("id")), ExpectedVersion: expected, Sources: []editing.SourceExpectation{}}
	for _, source := range in.Sources {
		if err = requireID(source.ID); err != nil {
			return nil, err
		}
		version, err := requiredVersion(source.ExpectedVersion, false)
		if err != nil {
			return nil, err
		}
		command.Sources = append(command.Sources, editing.SourceExpectation{ID: source.ID, ExpectedVersion: version})
	}
	value, err := a.Documents.ClearSources(c.Request.Context(), serverActor(c), command)
	if err != nil {
		return nil, err
	}
	return clearSourcesResponse{RemovedIDs: wireIDs(value.RemovedIDs), SourceSetVersion: value.SourceSetVersion}, nil
}

// listSourceComments publishes the notes of one original line.
func (a *API) listSourceComments(c *gin.Context) (any, error) {
	values, err := a.Documents.Comments(c.Request.Context(), requestID(c.Param("id")))
	if err != nil {
		return nil, err
	}
	return mapItems(values, commentDTO), nil
}

// addSourceComment writes one note on an original line; the author is the session account.
func (a *API) addSourceComment(c *gin.Context) (any, error) {
	in, err := decode[struct {
		Content  string `json:"content"`
		TargetID *int64 `json:"target_id,string"`
	}](c)
	if err != nil {
		return nil, err
	}
	if in.TargetID != nil {
		if err = requireID(*in.TargetID); err != nil {
			return nil, err
		}
	}
	comment, err := a.Documents.AddComment(c.Request.Context(), serverActor(c), editing.CommentDraft{
		SourceID: requestID(c.Param("id")),
		Content:  in.Content,
		TargetID: in.TargetID,
	})
	if err != nil {
		return nil, err
	}
	return commentDTO(comment), nil
}

// editSourceComment consumes the comment the entry already read: PATCH rewrites the content and
// DELETE removes the note, which answers with an empty body.
func (a *API) editSourceComment(c *gin.Context) (any, error) {
	in, err := decode[struct {
		Content         string `json:"content"`
		ExpectedVersion *int64 `json:"expected_version"`
	}](c)
	if err != nil {
		return nil, err
	}
	expected, err := requiredVersion(in.ExpectedVersion, false)
	if err != nil {
		return nil, err
	}
	known := c.MustGet("documentComment").(editing.Comment)
	remove := c.Request.Method == "DELETE"
	comment, err := a.Documents.EditComment(c.Request.Context(), serverActor(c), known, editing.CommentEdit{
		ID:              requestID(c.Param("id")),
		Content:         in.Content,
		ExpectedVersion: expected,
		Remove:          remove,
	})
	if err != nil {
		return nil, err
	}
	if remove {
		return nil, nil
	}
	return commentDTO(comment), nil
}

// authorizeDocuments declares the entry policy of the document routes with one fixed resource per
// route and one authorization decision. Comment writes first read the real note, because ownership
// decides whether the caller's own or the wider comment capability applies; the note is then bound
// for the handler, which never decodes it again.
func (a *API) authorizeDocuments(c *gin.Context) (bool, error) {
	route := c.Request.Method + " " + c.FullPath()
	ctx := c.Request.Context()
	actor := serverActor(c)
	resource := iam.Resource{}
	permission := ""
	comment := false
	switch route {
	case "GET /api/projects/:id/progress":
		resource, permission = iam.Resource{Kind: iam.ResourceProject, ID: requestID(c.Param("id"))}, iam.ReadProject
	case "GET /api/projects/:id/files":
		resource, permission = iam.Resource{Kind: iam.ResourceProject, ID: requestID(c.Param("id"))}, iam.ReadFile
	case "POST /api/projects/:id/files":
		resource, permission = iam.Resource{Kind: iam.ResourceProject, ID: requestID(c.Param("id"))}, iam.EditFile
	case "GET /api/files/:id":
		resource, permission = iam.Resource{Kind: iam.ResourceFile, ID: requestID(c.Param("id"))}, iam.ReadFile
	case "PATCH /api/files/:id", "DELETE /api/files/:id", "POST /api/files/:id/versions", "PUT /api/files/:id/active-version", "PUT /api/files/:id/image":
		resource, permission = iam.Resource{Kind: iam.ResourceFile, ID: requestID(c.Param("id"))}, iam.EditFile
	case "GET /api/file-versions/:id":
		resource, permission = iam.Resource{Kind: iam.ResourceFileVersion, ID: requestID(c.Param("id"))}, iam.ReadFile
	case "PUT /api/file-versions/:id/no-text", "POST /api/file-versions/:id/sources", "POST /api/file-versions/:id/clear-sources":
		resource, permission = iam.Resource{Kind: iam.ResourceFileVersion, ID: requestID(c.Param("id"))}, iam.EditSource
	case "GET /api/sources/:id/comments":
		resource, permission = iam.Resource{Kind: iam.ResourceSource, ID: requestID(c.Param("id"))}, iam.ReadFile
	case "POST /api/sources/:id/comments":
		resource, permission = iam.Resource{Kind: iam.ResourceSource, ID: requestID(c.Param("id"))}, iam.EditCommentOwn
	case "PATCH /api/comments/:id", "DELETE /api/comments/:id":
		comment = true
	default:
		return false, nil
	}
	if comment {
		known, err := a.Documents.Comment(ctx, requestID(c.Param("id")))
		if err != nil {
			return true, err
		}
		permission = iam.EditCommentOthers
		if known.UserID != nil && *known.UserID == actor.ID {
			permission = iam.EditCommentOwn
		}
		resource = iam.Resource{Kind: iam.ResourceSource, ID: known.SourceID}
		c.Set("documentComment", known)
	}
	scope, err := a.Access.Resolve(ctx, resource)
	if err != nil {
		return true, err
	}
	return true, a.Access.Authorize(ctx, actor, scope, permission)
}
