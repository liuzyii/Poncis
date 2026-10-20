package api

import (
	"time"

	"github.com/gin-gonic/gin"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/editing"
)

// Translation DTOs keep the existing public JSON contract outside the business package. A saved
// record names its author and time; the project is derived from the owning source.
type translationResponse struct {
	ID          int64      `json:"id,string"`
	ProjectID   int64      `json:"project_id,string"`
	SourceID    int64      `json:"source_id,string"`
	Content     string     `json:"content"`
	CreatedBy   *int64     `json:"created_by,string"`
	CreatorName string     `json:"creator_name"`
	CreatedAt   *time.Time `json:"created_at"`
}

// restoreCurrentTranslation appends one saved record as the newest text of the same source through
// the same save used for a manual edit.
func (a *API) restoreCurrentTranslation(c *gin.Context) (any, error) {
	value, err := a.Editing.RestoreTranslation(c.Request.Context(), biz.Actor{ID: actor(c).ID}, editing.RestoreTranslationCommand{
		SourceID: requestID(c.Param("id")),
		RecordID: requestID(c.Param("recordId")),
	})
	if err != nil {
		return nil, err
	}
	return translationDTO(value), nil
}

func translationDTO(value editing.Translation) translationResponse {
	return translationResponse{
		ID:          value.ID,
		ProjectID:   value.ProjectID,
		SourceID:    value.SourceID,
		Content:     value.Content,
		CreatedBy:   value.CreatedBy,
		CreatorName: value.CreatorName,
		CreatedAt:   value.CreatedAt,
	}
}
