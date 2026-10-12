package api

import (
	"time"

	"github.com/gin-gonic/gin"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/editing"
)

// Translation DTOs keep the existing public JSON contract outside the business package.
type saveTranslationRequest struct {
	TargetID        int64   `json:"target_id,string"`
	Content         *string `json:"content"`
	ExpectedVersion *int64  `json:"expected_version"`
}

type editTranslationRequest struct {
	Content         *string `json:"content"`
	ExpectedVersion *int64  `json:"expected_version"`
}

type translationResponse struct {
	ID                int64      `json:"id,string"`
	SourceID          int64      `json:"source_id,string"`
	TargetID          int64      `json:"target_id,string"`
	ContributorID     int64      `json:"contributor_id,string"`
	Content           string     `json:"content"`
	Selected          bool       `json:"selected"`
	SelectorID        *int64     `json:"selector_id,string"`
	SelectedAt        *time.Time `json:"selected_at"`
	SourceTextVersion int64      `json:"source_text_version"`
	Version           int64      `json:"version"`
	UpdatedBy         *int64     `json:"updated_by,string"`
	CreatedAt         *time.Time `json:"created_at"`
	UpdatedAt         *time.Time `json:"updated_at"`
}

// saveCurrentTranslation stores the shared current translation of a source and target. The
// request is already authenticated and authorized at the routing entry, so the service receives
// the signed-in identity and no permissions.
func (a *API) saveCurrentTranslation(c *gin.Context) (any, error) {
	in, err := decode[saveTranslationRequest](c)
	if err != nil {
		return nil, err
	}
	content, err := translationContent(in.Content, in.ExpectedVersion)
	if err != nil {
		return nil, err
	}
	if err = requireID(in.TargetID); err != nil {
		return nil, err
	}
	value, err := a.Editing.SaveTranslation(c.Request.Context(), biz.Actor{ID: actor(c).ID}, editing.SaveTranslationCommand{
		SourceID: requestID(c.Param("id")),
		TargetID: in.TargetID,
		Content:  content,
	})
	if err != nil {
		return nil, err
	}
	return translationDTO(value), nil
}

// editCurrentTranslation changes one existing shared translation by its own identifier.
func (a *API) editCurrentTranslation(c *gin.Context) (any, error) {
	in, err := decode[editTranslationRequest](c)
	if err != nil {
		return nil, err
	}
	content, err := translationContent(in.Content, in.ExpectedVersion)
	if err != nil {
		return nil, err
	}
	value, err := a.Editing.EditTranslation(c.Request.Context(), biz.Actor{ID: actor(c).ID}, editing.EditTranslationCommand{
		ID:      requestID(c.Param("id")),
		Content: content,
	})
	if err != nil {
		return nil, err
	}
	return translationDTO(value), nil
}

// translationContent validates JSON presence and the compatibility version once.
// A present empty string is a valid request to clear the shared current text.
func translationContent(content *string, expected *int64) (string, error) {
	if content == nil {
		return "", &biz.Error{Code: biz.CodeInvalid, Message: "content required"}
	}
	if expected != nil && *expected < 0 {
		return "", &biz.Error{Code: biz.CodeInvalid, Message: "expected_version is required"}
	}
	return *content, nil
}

func translationDTO(value editing.Translation) translationResponse {
	return translationResponse{
		ID:                value.ID,
		SourceID:          value.SourceID,
		TargetID:          value.TargetID,
		ContributorID:     value.ContributorID,
		Content:           value.Content,
		Selected:          value.Selected,
		SelectorID:        value.SelectorID,
		SelectedAt:        value.SelectedAt,
		SourceTextVersion: value.SourceTextVersion,
		Version:           value.Version,
		UpdatedBy:         value.UpdatedBy,
		CreatedAt:         value.CreatedAt,
		UpdatedAt:         value.UpdatedAt,
	}
}
