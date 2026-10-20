package api

import (
	"slices"
	"strconv"

	"github.com/gin-gonic/gin"
	"poncis/backend/internal/biz/editing"
	"poncis/backend/internal/biz/iam"
)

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
	PageID       int64                 `json:"page_id,string"`
	Sources      []sourceResponse      `json:"sources"`
	Translations []translationResponse `json:"translations"`
	Proofs       []proofResponse       `json:"proofs"`
	SourceIDs    map[string]string     `json:"source_ids"`
}

func (a *API) authorizeSave(c *gin.Context) (bool, error) {
	if c.Request.Method != "POST" || c.FullPath() != "/api/projects/:id/edits" {
		return false, nil
	}
	in, err := decodeLimit[saveEditsRequest](c, 16*1024*1024)
	if err != nil {
		return true, err
	}
	scope, err := a.Access.Resolve(c.Request.Context(), iam.Resource{Kind: iam.ResourceProject, ID: requestID(c.Param("id"))})
	if err != nil {
		return true, err
	}
	caps, err := a.Access.Capability(c.Request.Context(), serverActor(c), scope, iam.ReadPage)
	if err != nil {
		return true, err
	}
	for _, page := range in.Pages {
		for _, entry := range page.Entries {
			if entry.Source != nil && !slices.Contains(caps.Permissions, iam.EditSource) {
				return true, forbidden()
			}
			if entry.Translation != nil && !slices.Contains(caps.Permissions, iam.EditTranslation) {
				return true, forbidden()
			}
			if entry.Proof != nil && !slices.Contains(caps.Permissions, iam.Select) {
				return true, forbidden()
			}
		}
	}
	c.Set("saveEdits", in)
	return true, nil
}
func (a *API) saveEdits(c *gin.Context) (any, error) {
	in := c.MustGet("saveEdits").(saveEditsRequest)
	command := editing.SaveCommand{ProjectID: requestID(c.Param("id"))}
	for _, page := range in.Pages {
		p := editing.PageEdits{PageID: page.PageID}
		for _, entry := range page.Entries {
			e := editing.EntryEdits{SourceID: entry.SourceID, ClientKey: entry.ClientKey}
			if s := entry.Source; s != nil {
				e.Source = &editing.SourcePatch{Raw: s.Raw, X: s.X, Y: s.Y, ClearPosition: s.ClearPosition, PositionType: s.PositionType, Order: s.Order}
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
