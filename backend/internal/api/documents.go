package api

import (
	"time"

	"github.com/gin-gonic/gin"

	"poncis/backend/internal/biz/editing"
	"poncis/backend/internal/biz/iam"
)

type documentPageResponse struct {
	ID          int64  `json:"id,string"`
	ProjectID   int64  `json:"project_id,string"`
	Name        string `json:"name"`
	DisplayName string `json:"display_name"`
	Kind        string `json:"kind"`
	AssetID     *int64 `json:"asset_id,string"`
	OrderKey    int64  `json:"order_key"`
}
type commentResponse struct {
	ID        int64     `json:"id,string"`
	SourceID  int64     `json:"source_id,string"`
	Content   string    `json:"content"`
	UserID    *int64    `json:"user_id,string"`
	CreatedAt time.Time `json:"created_at"`
	Version   int64     `json:"version"`
}
type documentPageDetailsResponse struct {
	Page    documentPageResponse `json:"page"`
	Sources []sourceResponse     `json:"sources"`
}
type clearSourcesResponse struct {
	RemovedIDs []string `json:"removed_ids"`
}
type progressResponse struct {
	RequiredCount   int `json:"required_count"`
	TranslatedCount int `json:"translated_count"`
	ProofreadCount  int `json:"proofread_count"`
}

// documentPageDTO publishes one page's public fields; it owns its asset directly.
func documentPageDTO(value editing.Page) documentPageResponse {
	return documentPageResponse{
		ID:          value.ID,
		ProjectID:   value.ProjectID,
		Name:        value.Name,
		DisplayName: value.DisplayName,
		Kind:        value.Kind,
		AssetID:     value.AssetID,
		OrderKey:    value.OrderKey,
	}
}

// commentDTO publishes the seven public note fields; the chapter is not repeated here.
func commentDTO(value editing.Comment) commentResponse {
	return commentResponse{
		ID:        value.ID,
		SourceID:  value.SourceID,
		Content:   value.Content,
		UserID:    value.UserID,
		CreatedAt: value.CreatedAt,
		Version:   value.Version,
	}
}

func (a *API) registerDocuments(g *gin.RouterGroup) {
	g.GET("/projects/:id/progress", a.respond(200, a.editingProgress))
	g.GET("/projects/:id/pages", a.respond(200, a.listDocumentPages))
	g.POST("/projects/:id/pages", a.respond(201, a.createDocumentPage))
	g.GET("/pages/:id", a.respond(200, a.documentPageDetails))
	g.PATCH("/pages/:id", a.respond(200, a.editDocumentPage))
	g.PUT("/pages/:id/asset", a.respond(200, a.replaceDocumentAsset))
	g.DELETE("/pages/:id", a.respond(204, a.deleteDocumentPage))
	g.POST("/pages/:id/sources", a.respond(201, a.addDocumentSource))
	g.POST("/pages/:id/clear-sources", a.respond(200, a.clearDocumentSources))
	g.GET("/sources/:id/comments", a.respond(200, a.listSourceComments))
	g.POST("/sources/:id/comments", a.respond(201, a.addSourceComment))
	g.PATCH("/comments/:id", a.respond(200, a.editSourceComment))
	g.DELETE("/comments/:id", a.respond(204, a.editSourceComment))
}

// editingProgress counts the chapter's required lines, optionally inside one page of the chapter.
func (a *API) editingProgress(c *gin.Context) (any, error) {
	query := editing.ProgressQuery{ProjectID: requestID(c.Param("id"))}
	if scope := requestID(c.Query("scope_page_id")); scope != 0 {
		query.PageID = &scope
	}
	progress, err := a.Documents.Progress(c.Request.Context(), query)
	if err != nil {
		return nil, err
	}
	return progressResponse{
		RequiredCount:   progress.RequiredCount,
		TranslatedCount: progress.TranslatedCount,
		ProofreadCount:  progress.ProofreadCount,
	}, nil
}

// listDocumentPages publishes the chapter's pages.
func (a *API) listDocumentPages(c *gin.Context) (any, error) {
	values, err := a.Documents.Files(c.Request.Context(), requestID(c.Param("id")))
	if err != nil {
		return nil, err
	}
	return mapItems(values, documentPageDTO), nil
}

// createDocumentPage adds one image or text page to the chapter.
func (a *API) createDocumentPage(c *gin.Context) (any, error) {
	in, err := decode[struct {
		Name     string `json:"name"`
		Kind     string `json:"kind"`
		OrderKey *int64 `json:"order_key"`
	}](c)
	if err != nil {
		return nil, err
	}
	draft := editing.PageDraft{ProjectID: requestID(c.Param("id")), Name: in.Name, Kind: in.Kind}
	if in.OrderKey != nil {
		draft.OrderKey = *in.OrderKey
	}
	page, err := a.Documents.CreateFile(c.Request.Context(), serverActor(c), draft)
	if err != nil {
		return nil, err
	}
	return documentPageDTO(page), nil
}

// documentPageDetails publishes the page with the live lines of its current source set.
func (a *API) documentPageDetails(c *gin.Context) (any, error) {
	details, err := a.Documents.PageDetails(c.Request.Context(), requestID(c.Param("id")))
	if err != nil {
		return nil, err
	}
	sources := mapItems(details.Sources, sourceDTO)
	return documentPageDetailsResponse{Page: documentPageDTO(details.Page), Sources: sources}, nil
}

// editDocumentPage merges the offered page fields.
func (a *API) editDocumentPage(c *gin.Context) (any, error) {
	in, err := decode[struct {
		DisplayName *string `json:"display_name"`
		OrderKey    *int64  `json:"order_key"`
	}](c)
	if err != nil {
		return nil, err
	}
	page, err := a.Documents.EditFile(c.Request.Context(), serverActor(c), editing.PageEdit{
		ID:          requestID(c.Param("id")),
		DisplayName: in.DisplayName,
		OrderKey:    in.OrderKey,
	})
	if err != nil {
		return nil, err
	}
	return documentPageDTO(page), nil
}

// deleteDocumentPage removes one page.
func (a *API) deleteDocumentPage(c *gin.Context) (any, error) {
	return nil, a.Documents.DeleteFile(c.Request.Context(), serverActor(c), editing.PageDelete{
		ID: requestID(c.Param("id")),
	})
}

func (a *API) replaceDocumentAsset(c *gin.Context) (any, error) {
	in, err := decode[struct {
		AssetID int64 `json:"asset_id,string"`
	}](c)
	if err != nil {
		return nil, err
	}
	if err = requireID(in.AssetID); err != nil {
		return nil, err
	}
	page, err := a.Documents.ReplaceAsset(c.Request.Context(), serverActor(c), editing.PageAssetReplacement{
		PageID: requestID(c.Param("id")), AssetID: in.AssetID,
	})
	if err != nil {
		return nil, err
	}
	return documentPageDTO(page), nil
}

// addDocumentSource adds one original line to the page named by the path. Its requirement is
// derived on read (a blank text page line is a separator), never accepted from the client.
func (a *API) addDocumentSource(c *gin.Context) (any, error) {
	in, err := decode[struct {
		Raw          string   `json:"raw"`
		Order        *int64   `json:"order"`
		X            *float64 `json:"x"`
		Y            *float64 `json:"y"`
		PositionType *string  `json:"position_type"`
	}](c)
	if err != nil {
		return nil, err
	}
	if in.Order != nil && *in.Order <= 0 {
		return nil, invalid("order must be positive")
	}
	value := editing.Source{
		Raw:          in.Raw,
		X:            in.X,
		Y:            in.Y,
		PositionType: in.PositionType,
	}
	if in.Order != nil {
		value.Order = *in.Order
	}
	source, err := a.Documents.AddSource(c.Request.Context(), serverActor(c), editing.SourceDraft{
		PageID: requestID(c.Param("id")),
		Source: value,
	})
	if err != nil {
		return nil, err
	}
	return sourceDTO(source), nil
}

func (a *API) clearDocumentSources(c *gin.Context) (any, error) {
	in, err := decode[struct {
		Sources []struct {
			ID int64 `json:"id,string"`
		} `json:"sources"`
	}](c)
	if err != nil {
		return nil, err
	}
	if in.Sources == nil {
		return nil, invalid("sources is required")
	}
	command := editing.ClearSourcesCommand{PageID: requestID(c.Param("id")), Sources: []editing.SourceExpectation{}}
	for _, source := range in.Sources {
		if err = requireID(source.ID); err != nil {
			return nil, err
		}
		command.Sources = append(command.Sources, editing.SourceExpectation{ID: source.ID})
	}
	value, err := a.Documents.ClearSources(c.Request.Context(), serverActor(c), command)
	if err != nil {
		return nil, err
	}
	return clearSourcesResponse{RemovedIDs: wireIDs(value.RemovedIDs)}, nil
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
		Content string `json:"content"`
	}](c)
	if err != nil {
		return nil, err
	}
	comment, err := a.Documents.AddComment(c.Request.Context(), serverActor(c), editing.CommentDraft{
		SourceID: requestID(c.Param("id")),
		Content:  in.Content,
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
	case "GET /api/projects/:id/pages":
		resource, permission = iam.Resource{Kind: iam.ResourceProject, ID: requestID(c.Param("id"))}, iam.ReadPage
	case "POST /api/projects/:id/pages":
		resource, permission = iam.Resource{Kind: iam.ResourceProject, ID: requestID(c.Param("id"))}, iam.EditPage
	case "GET /api/pages/:id":
		resource, permission = iam.Resource{Kind: iam.ResourcePage, ID: requestID(c.Param("id"))}, iam.ReadPage
	case "PATCH /api/pages/:id", "DELETE /api/pages/:id", "PUT /api/pages/:id/asset":
		resource, permission = iam.Resource{Kind: iam.ResourcePage, ID: requestID(c.Param("id"))}, iam.EditPage
	case "POST /api/pages/:id/sources", "POST /api/pages/:id/clear-sources":
		resource, permission = iam.Resource{Kind: iam.ResourcePage, ID: requestID(c.Param("id"))}, iam.EditSource
	case "GET /api/sources/:id/comments":
		resource, permission = iam.Resource{Kind: iam.ResourceSource, ID: requestID(c.Param("id"))}, iam.ReadPage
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
