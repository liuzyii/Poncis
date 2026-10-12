package api

import (
	"time"

	"github.com/gin-gonic/gin"

	"poncis/backend/internal/biz/editing"
)

type sourceRevisionResponse struct {
	ID             int64      `json:"id,string"`
	SourceID       int64      `json:"source_id,string"`
	Content        string     `json:"content"`
	X              *float64   `json:"x"`
	Y              *float64   `json:"y"`
	PositionType   *string    `json:"position_type"`
	LineBreakAfter *bool      `json:"line_break_after"`
	SourceVersion  *int64     `json:"source_version"`
	EditorName     string     `json:"editor_name"`
	OccurredAt     *time.Time `json:"occurred_at"`
	RecordedAt     time.Time  `json:"recorded_at"`
}
type translationRevisionResponse struct {
	ID                 int64      `json:"id,string"`
	TranslationID      int64      `json:"translation_id,string"`
	Content            string     `json:"content"`
	Selected           *bool      `json:"selected"`
	TranslationVersion *int64     `json:"translation_version"`
	EditorName         string     `json:"editor_name"`
	OccurredAt         *time.Time `json:"occurred_at"`
	RecordedAt         time.Time  `json:"recorded_at"`
	TaskID             *int64     `json:"task_id,string"`
}

// getSource returns one original text line; archived and historical pages stay readable.
func (a *API) getSource(c *gin.Context) (any, error) {
	value, err := a.Editing.Source(c.Request.Context(), requestID(c.Param("id")))
	if err != nil {
		return nil, err
	}
	return sourceDTO(value), nil
}

// getTranslation returns one shared current translation.
func (a *API) getTranslation(c *gin.Context) (any, error) {
	value, err := a.Editing.Translation(c.Request.Context(), requestID(c.Param("id")))
	if err != nil {
		return nil, err
	}
	return translationDTO(value), nil
}

// listTranslations returns the shared current translation of a source and target: zero or one row.
func (a *API) listTranslations(c *gin.Context) (any, error) {
	targetID := requestID(c.Query("target_id"))
	if err := requireID(targetID); err != nil {
		return nil, err
	}
	rows, err := a.Editing.Translations(c.Request.Context(), requestID(c.Param("id")), targetID)
	if err != nil {
		return nil, err
	}
	return mapItems(rows, translationDTO), nil
}

// sourceHistory returns the revisions of one original text line, oldest first.
func (a *API) sourceHistory(c *gin.Context) (any, error) {
	rows, err := a.Editing.SourceHistory(c.Request.Context(), requestID(c.Param("id")))
	if err != nil {
		return nil, err
	}
	return mapItems(rows, sourceRevisionDTO), nil
}

// translationHistory returns the revisions of one shared translation, oldest first.
func (a *API) translationHistory(c *gin.Context) (any, error) {
	rows, err := a.Editing.TranslationHistory(c.Request.Context(), requestID(c.Param("id")))
	if err != nil {
		return nil, err
	}
	return mapItems(rows, translationRevisionDTO), nil
}

func sourceRevisionDTO(v editing.SourceRevision) sourceRevisionResponse {
	return sourceRevisionResponse{
		ID:             v.ID,
		SourceID:       v.SourceID,
		Content:        v.Content,
		X:              v.X,
		Y:              v.Y,
		PositionType:   v.PositionType,
		LineBreakAfter: v.LineBreakAfter,
		SourceVersion:  v.SourceVersion,
		EditorName:     v.EditorName,
		OccurredAt:     v.OccurredAt,
		RecordedAt:     v.RecordedAt,
	}
}

func translationRevisionDTO(v editing.TranslationRevision) translationRevisionResponse {
	return translationRevisionResponse{
		ID:                 v.ID,
		TranslationID:      v.TranslationID,
		Content:            v.Content,
		Selected:           v.Selected,
		TranslationVersion: v.TranslationVersion,
		EditorName:         v.EditorName,
		OccurredAt:         v.OccurredAt,
		RecordedAt:         v.RecordedAt,
		TaskID:             v.TaskID,
	}
}
