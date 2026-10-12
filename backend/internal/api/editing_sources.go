package api

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/editing"
)

type sourceEditRequest struct {
	ExpectedVersion int64    `json:"expected_version"`
	Content         *string  `json:"content"`
	X               *float64 `json:"x"`
	Y               *float64 `json:"y"`
	ClearPosition   bool     `json:"clear_position"`
	PositionType    *string  `json:"position_type"`
	LineBreakAfter  *bool    `json:"line_break_after"`
	OrderKey        *int64   `json:"order_key"`
	Requirement     *string  `json:"requirement"`
	Archived        *bool    `json:"archived"`
}
type sourceResponse struct {
	ID             int64    `json:"id,string"`
	FileVersionID  int64    `json:"file_version_id,string"`
	OrderKey       int64    `json:"order_key"`
	Content        string   `json:"content"`
	X              *float64 `json:"x"`
	Y              *float64 `json:"y"`
	PositionType   *string  `json:"position_type"`
	LineBreakAfter *bool    `json:"line_break_after"`
	Requirement    string   `json:"requirement"`
	Archived       bool     `json:"archived"`
	TextVersion    int64    `json:"text_version"`
	Version        int64    `json:"version"`
}
type proofreadRequest struct {
	ExpectedVersion *int64 `json:"expected_version"`
}
type restoreTranslationRequest struct {
	HistoryID       int64  `json:"history_id,string"`
	ExpectedVersion *int64 `json:"expected_version"`
}

// editSource saves one original text line. The request is already authenticated and authorized for
// this route, so the command receives the signed-in identity and no permissions.
func (a *API) editSource(c *gin.Context) (any, error) {
	in, err := decode[sourceEditRequest](c)
	if err != nil {
		return nil, err
	}
	value, err := a.Editing.EditSource(c.Request.Context(), biz.Actor{ID: actor(c).ID}, editing.EditSourceCommand{
		ID: requestID(c.Param("id")),
		Patch: editing.SourcePatch{
			ExpectedVersion: in.ExpectedVersion,
			Content:         in.Content,
			X:               in.X,
			Y:               in.Y,
			ClearPosition:   in.ClearPosition,
			PositionType:    in.PositionType,
			LineBreakAfter:  in.LineBreakAfter,
			OrderKey:        in.OrderKey,
			Requirement:     in.Requirement,
			Archived:        in.Archived,
		},
	})
	if err != nil {
		return nil, err
	}
	return sourceDTO(value), nil
}

// proofreadTranslation confirms with PUT and withdraws with DELETE on the same path.
func (a *API) proofreadTranslation(c *gin.Context) (any, error) {
	in, err := decode[proofreadRequest](c)
	if err != nil {
		return nil, err
	}
	version, err := requiredVersion(in.ExpectedVersion, false)
	if err != nil {
		return nil, err
	}
	value, err := a.Editing.Proofread(c.Request.Context(), biz.Actor{ID: actor(c).ID}, editing.ProofreadCommand{
		ID:              requestID(c.Param("id")),
		Selected:        c.Request.Method == http.MethodPut,
		ExpectedVersion: version,
	})
	if err != nil {
		return nil, err
	}
	return translationDTO(value), nil
}

// restoreCurrentTranslation brings one revision back as the shared current translation. The
// compatibility version is validated but a human restore is last-write-wins, so it never conflicts.
func (a *API) restoreCurrentTranslation(c *gin.Context) (any, error) {
	in, err := decode[restoreTranslationRequest](c)
	if err != nil {
		return nil, err
	}
	if err = requireID(in.HistoryID); err != nil {
		return nil, err
	}
	if in.ExpectedVersion != nil && *in.ExpectedVersion < 0 {
		return nil, &biz.Error{Code: biz.CodeInvalid, Message: "expected_version is required"}
	}
	value, err := a.Editing.RestoreTranslation(c.Request.Context(), biz.Actor{ID: actor(c).ID}, editing.RestoreTranslationCommand{
		ID:        requestID(c.Param("id")),
		HistoryID: in.HistoryID,
	})
	if err != nil {
		return nil, err
	}
	return translationDTO(value), nil
}

func sourceDTO(value editing.Source) sourceResponse {
	return sourceResponse{
		ID:             value.ID,
		FileVersionID:  value.FileVersionID,
		OrderKey:       value.OrderKey,
		Content:        value.Content,
		X:              value.X,
		Y:              value.Y,
		PositionType:   value.PositionType,
		LineBreakAfter: value.LineBreakAfter,
		Requirement:    value.Requirement,
		Archived:       value.Archived,
		TextVersion:    value.TextVersion,
		Version:        value.Version,
	}
}
