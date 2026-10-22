package api

import (
	"github.com/gin-gonic/gin"

	"poncis/backend/internal/biz/editing"
	"poncis/backend/internal/biz/iam"
)

func (a *API) registerPages(g *gin.RouterGroup) {
	g.GET("/projects/:id/progress", a.respond(200, a.requirePermission(iam.ResourceProject, iam.ReadProject), a.editingProgress))
	g.GET("/projects/:id/pages", a.respond(200, a.requirePermission(iam.ResourceProject, iam.ReadPage), a.listDocumentPages))
	g.POST("/projects/:id/pages", a.respond(201, a.requirePermission(iam.ResourceProject, iam.EditPage), a.createDocumentPage))
	g.GET("/pages/:id", a.respond(200, a.requirePermission(iam.ResourcePage, iam.ReadPage), a.documentPageDetails))
	g.PATCH("/pages/:id", a.respond(200, a.requirePermission(iam.ResourcePage, iam.EditPage), a.editDocumentPage))
	g.PUT("/pages/:id/asset", a.respond(200, a.requirePermission(iam.ResourcePage, iam.EditPage), a.replaceDocumentAsset))
	g.DELETE("/pages/:id", a.respond(204, a.requirePermission(iam.ResourcePage, iam.EditPage), a.deleteDocumentPage))
}

type documentPageResponse struct {
	ID          int64  `json:"id,string"`
	ProjectID   int64  `json:"project_id,string"`
	Name        string `json:"name"`
	DisplayName string `json:"display_name"`
	Kind        string `json:"kind"`
	AssetID     *int64 `json:"asset_id,string"`
	OrderKey    int64  `json:"order_key"`
}

type documentPageDetailsResponse struct {
	Page    documentPageResponse `json:"page"`
	Sources []sourceResponse     `json:"sources"`
}

type progressResponse struct {
	RequiredCount   int `json:"required_count"`
	TranslatedCount int `json:"translated_count"`
	ProofreadCount  int `json:"proofread_count"`
}

// documentPageDTO publishes one page's public fields; it owns its asset directly.
func documentPageDTO(value editing.Page) documentPageResponse { return documentPageResponse(value) }

// editingProgress counts the chapter's required lines, optionally inside one page of the chapter.
func (a *API) editingProgress(c *gin.Context) (any, error) {
	query := editing.ProgressQuery{ProjectID: requestID(c.Param("id"))}
	if scope := requestID(c.Query("scope_page_id")); scope != 0 {
		query.PageID = &scope
	}
	progress, err := a.Editing.Progress(c.Request.Context(), query)
	if err != nil {
		return nil, err
	}
	return progressResponse(progress), nil
}

// listDocumentPages publishes the chapter's pages.
func (a *API) listDocumentPages(c *gin.Context) (any, error) {
	values, err := a.Editing.Pages(c.Request.Context(), requestID(c.Param("id")))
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
	page, err := a.Editing.CreatePage(c.Request.Context(), serverActor(c), draft)
	if err != nil {
		return nil, err
	}
	return documentPageDTO(page), nil
}

// documentPageDetails publishes the page with the live lines of its current source set.
func (a *API) documentPageDetails(c *gin.Context) (any, error) {
	details, err := a.Editing.PageDetails(c.Request.Context(), requestID(c.Param("id")))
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
	page, err := a.Editing.EditPage(c.Request.Context(), serverActor(c), editing.PageEdit{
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
	return nil, a.Editing.DeletePage(c.Request.Context(), serverActor(c), editing.PageDelete{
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
	page, err := a.Editing.ReplaceAsset(c.Request.Context(), serverActor(c), editing.PageAssetReplacement{
		PageID: requestID(c.Param("id")), AssetID: in.AssetID,
	})
	if err != nil {
		return nil, err
	}
	return documentPageDTO(page), nil
}
