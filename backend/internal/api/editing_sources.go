package api

import (
	"time"

	"github.com/gin-gonic/gin"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/editing"
)

type sourceEditRequest struct {
	Raw           *string  `json:"raw"`
	X             *float64 `json:"x"`
	Y             *float64 `json:"y"`
	ClearPosition bool     `json:"clear_position"`
	PositionType  *string  `json:"position_type"`
	Order         *int64   `json:"order"`
}
type sourceResponse struct {
	ID           int64                `json:"id,string"`
	PageID       int64                `json:"page_id,string"`
	Order        int64                `json:"order"`
	Raw          string               `json:"raw"`
	X            *float64             `json:"x"`
	Y            *float64             `json:"y"`
	PositionType *string              `json:"position_type"`
	Requirement  string               `json:"requirement"`
	Translation  *translationResponse `json:"translation,omitempty"`
	Proof        *proofResponse       `json:"proof,omitempty"`
}
type proofResponse struct {
	ID          int64      `json:"id,string"`
	ProjectID   int64      `json:"project_id,string"`
	SourceID    int64      `json:"source_id,string"`
	Content     string     `json:"content"`
	CreatedBy   *int64     `json:"created_by,string"`
	CreatorName string     `json:"creator_name"`
	CreatedAt   *time.Time `json:"created_at"`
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

func proofDTO(value editing.Proof) proofResponse {
	return proofResponse{
		ID:          value.ID,
		ProjectID:   value.ProjectID,
		SourceID:    value.SourceID,
		Content:     value.Content,
		CreatedBy:   value.CreatedBy,
		CreatorName: value.CreatorName,
		CreatedAt:   value.CreatedAt,
	}
}

func (a *API) deleteSource(c *gin.Context) (any, error) {
	return nil, a.Documents.DeleteSource(c.Request.Context(), biz.Actor{ID: actor(c).ID}, requestID(c.Param("id")))
}
