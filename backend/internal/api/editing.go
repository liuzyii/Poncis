package api

import (
	"slices"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"poncis/backend/internal/biz/editing"
	"poncis/backend/internal/biz/iam"
)

func (a *API) registerEditing(g *gin.RouterGroup) {
	g.POST("/projects/:id/edits", a.respond(200, a.authorizeSave, a.saveEdits))
	g.POST("/pages/:id/sources", a.respond(201, a.requirePermission(iam.ResourcePage, iam.EditSource), a.addDocumentSource))
	g.POST("/pages/:id/clear-sources", a.respond(200, a.requirePermission(iam.ResourcePage, iam.EditSource), a.clearDocumentSources))
	g.DELETE("/sources/:id", a.respond(204, a.requirePermission(iam.ResourceSource, iam.EditSource), a.deleteSource))
	g.GET("/sources/:id/translations", a.respond(200, a.requirePermission(iam.ResourceSource, iam.ReadPage), a.listTranslations))
	g.POST("/sources/:id/translations/:recordId/restore", a.respond(200, a.requirePermission(iam.ResourceSource, iam.EditTranslation), a.restoreCurrentTranslation))
	g.GET("/sources/:id/proofs", a.respond(200, a.requirePermission(iam.ResourceSource, iam.ReadPage), a.listSourceProofs))
	g.POST("/sources/:id/proofs/:recordId/restore", a.respond(200, a.requirePermission(iam.ResourceSource, iam.Select), a.restoreProof))
}

// savedTextResponse is the common wire representation of independent translation and proof records.
type savedTextResponse struct {
	ID          int64      `json:"id,string"`
	ProjectID   int64      `json:"project_id,string"`
	SourceID    int64      `json:"source_id,string"`
	Content     string     `json:"content"`
	CreatedBy   *int64     `json:"created_by,string"`
	CreatorName string     `json:"creator_name"`
	CreatedAt   *time.Time `json:"created_at"`
}

// listTranslations returns the retained saved texts of one source, newest first.
func (a *API) listTranslations(c *gin.Context) (any, error) {
	rows, err := a.Editing.Translations(c.Request.Context(), requestID(c.Param("id")))
	if err != nil {
		return nil, err
	}
	return mapItems(rows, translationDTO), nil
}

type sourceEditRequest struct {
	Raw           *string  `json:"raw"`
	X             *float64 `json:"x"`
	Y             *float64 `json:"y"`
	ClearPosition bool     `json:"clear_position"`
	PositionType  *string  `json:"position_type"`
	Order         *int64   `json:"order"`
}

type sourceResponse struct {
	ID           int64              `json:"id,string"`
	PageID       int64              `json:"page_id,string"`
	Order        int64              `json:"order"`
	Raw          string             `json:"raw"`
	X            *float64           `json:"x"`
	Y            *float64           `json:"y"`
	PositionType *string            `json:"position_type"`
	Requirement  string             `json:"requirement"`
	Translation  *savedTextResponse `json:"translation,omitempty"`
	Proof        *savedTextResponse `json:"proof,omitempty"`
}

func sourceDTO(value editing.Source) sourceResponse {
	out := sourceResponse{
		ID:           value.ID,
		PageID:       value.PageID,
		Order:        value.Order,
		Raw:          value.Raw,
		X:            value.X,
		Y:            value.Y,
		PositionType: value.PositionType,
		Requirement:  value.Requirement,
	}
	if value.Translation != nil {
		translation := translationDTO(*value.Translation)
		out.Translation = &translation
	}
	if value.Proof != nil {
		proof := proofDTO(*value.Proof)
		out.Proof = &proof
	}
	return out
}

func proofDTO(value editing.Proof) savedTextResponse { return savedTextResponse(value) }

func (a *API) deleteSource(c *gin.Context) (any, error) {
	return nil, a.Editing.DeleteSource(c.Request.Context(), serverActor(c), requestID(c.Param("id")))
}

type saveEditsRequest struct {
	Pages []savePageRequest `json:"pages"`
}

type savePageRequest struct {
	PageID  int64              `json:"page_id,string"`
	Entries []saveEntryRequest `json:"entries"`
}

type saveEntryRequest struct {
	SourceID    int64              `json:"source_id,string"`
	ClientKey   string             `json:"client_key"`
	Source      *sourceEditRequest `json:"source"`
	Translation *saveTextRequest   `json:"translation"`
	Proof       *saveTextRequest   `json:"proof"`
}

type saveTextRequest struct {
	Content string `json:"content"`
}

type savedPageResponse struct {
	PageID       int64               `json:"page_id,string"`
	Sources      []sourceResponse    `json:"sources"`
	Translations []savedTextResponse `json:"translations"`
	Proofs       []savedTextResponse `json:"proofs"`
	SourceIDs    map[string]string   `json:"source_ids"`
}

func (a *API) authorizeSave(c *gin.Context) error {
	in, err := decodeLimit[saveEditsRequest](c, 16*1024*1024)
	if err != nil {
		return err
	}
	scope, err := a.Access.Resolve(c.Request.Context(), iam.Resource{Kind: iam.ResourceProject, ID: requestID(c.Param("id"))})
	if err != nil {
		return err
	}
	caps, err := a.Access.Capability(c.Request.Context(), serverActor(c), scope, iam.ReadPage)
	if err != nil {
		return err
	}
	for _, page := range in.Pages {
		for _, entry := range page.Entries {
			if entry.Source != nil && !slices.Contains(caps.Permissions, iam.EditSource) {
				return forbidden()
			}
			if entry.Translation != nil && !slices.Contains(caps.Permissions, iam.EditTranslation) {
				return forbidden()
			}
			if entry.Proof != nil && !slices.Contains(caps.Permissions, iam.Select) {
				return forbidden()
			}
		}
	}
	c.Set("saveEdits", in)
	return nil
}

func (a *API) saveEdits(c *gin.Context) (any, error) {
	in := c.MustGet("saveEdits").(saveEditsRequest)
	command := editing.SaveCommand{ProjectID: requestID(c.Param("id"))}
	for _, page := range in.Pages {
		p := editing.PageEdits{PageID: page.PageID}
		for _, entry := range page.Entries {
			e := editing.EntryEdits{SourceID: entry.SourceID, ClientKey: entry.ClientKey}
			if s := entry.Source; s != nil {
				patch := editing.SourcePatch(*s)
				e.Source = &patch
			}
			if t := entry.Translation; t != nil {
				e.Translation = &editing.TranslationEdit{Content: t.Content}
			}
			if proof := entry.Proof; proof != nil {
				e.Proof = &editing.ProofEdit{Content: proof.Content}
			}
			p.Entries = append(p.Entries, e)
		}
		command.Pages = append(command.Pages, p)
	}
	result, err := a.Editing.Save(c.Request.Context(), serverActor(c), command)
	if err != nil {
		return nil, err
	}
	return saveResultDTO(result), nil
}

// saveResultDTO publishes the committed pages so a lost response can be rebuilt from this answer.
func saveResultDTO(result editing.SaveResult) any {
	pages := []savedPageResponse{}
	for _, p := range result.Pages {
		ids := map[string]string{}
		for key, id := range p.SourceIDs {
			ids[key] = strconv.FormatInt(id, 10)
		}
		pages = append(pages, savedPageResponse{
			PageID:       p.PageID,
			Sources:      mapItems(p.Sources, sourceDTO),
			Translations: mapItems(p.Translations, translationDTO),
			Proofs:       mapItems(p.Proofs, proofDTO),
			SourceIDs:    ids,
		})
	}
	return gin.H{"pages": pages}
}

// restoreCurrentTranslation appends one saved record as the newest text of the same source through
// the same save used for a manual edit.
func (a *API) restoreCurrentTranslation(c *gin.Context) (any, error) {
	value, err := a.Editing.RestoreTranslation(c.Request.Context(), serverActor(c), editing.RestoreTranslationCommand{
		SourceID: requestID(c.Param("id")),
		RecordID: requestID(c.Param("recordId")),
	})
	if err != nil {
		return nil, err
	}
	return translationDTO(value), nil
}

func translationDTO(value editing.Translation) savedTextResponse { return savedTextResponse(value) }

// listSourceProofs lists the retained saved proofreading texts of one source, newest first.
func (a *API) listSourceProofs(c *gin.Context) (any, error) {
	values, err := a.Editing.Proofs(c.Request.Context(), requestID(c.Param("id")))
	if err != nil {
		return nil, err
	}
	return mapItems(values, proofDTO), nil
}

// restoreProof appends one saved proofreading record as the newest proofreading text of the same
// source. It never writes back to the translation.
func (a *API) restoreProof(c *gin.Context) (any, error) {
	value, err := a.Editing.RestoreProof(c.Request.Context(), serverActor(c), editing.RestoreProofCommand{
		SourceID: requestID(c.Param("id")),
		RecordID: requestID(c.Param("recordId")),
	})
	if err != nil {
		return nil, err
	}
	return proofDTO(value), nil
}

type clearSourcesResponse struct {
	RemovedIDs []string `json:"removed_ids"`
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
	source, err := a.Editing.AddSource(c.Request.Context(), serverActor(c), editing.SourceDraft{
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
	value, err := a.Editing.ClearSources(c.Request.Context(), serverActor(c), command)
	if err != nil {
		return nil, err
	}
	return clearSourcesResponse{RemovedIDs: wireIDs(value.RemovedIDs)}, nil
}
