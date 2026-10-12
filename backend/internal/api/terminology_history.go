package api

import (
	"time"

	"github.com/gin-gonic/gin"

	"poncis/backend/internal/biz/terminology"
)

type termRevisionResponse struct {
	ID         int64     `json:"id,string"`
	TermID     int64     `json:"term_id,string"`
	Source     string    `json:"source"`
	Target     string    `json:"target"`
	Tip        string    `json:"tip"`
	EditorName string    `json:"editor_name"`
	Version    int64     `json:"term_version"`
	RecordedAt time.Time `json:"recorded_at"`
}

func termRevisionView(value terminology.Revision) termRevisionResponse {
	return termRevisionResponse{
		ID: value.ID, TermID: value.TermID,
		Source: value.Source, Target: value.Target, Tip: value.Tip,
		EditorName: value.EditorName, Version: value.Version, RecordedAt: value.RecordedAt,
	}
}

func (a *API) termHistory(c *gin.Context) (any, error) {
	rows, err := a.Terms.History(c.Request.Context(), requestID(c.Param("id")))
	if err != nil {
		return nil, err
	}
	return mapItems(rows, termRevisionView), nil
}
