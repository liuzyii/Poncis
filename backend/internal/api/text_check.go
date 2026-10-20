package api

import (
	"log/slog"
	"slices"

	"github.com/gin-gonic/gin"

	"poncis/backend/internal/biz/automation"
	"poncis/backend/internal/biz/iam"
)

func (a *API) registerTextChecks(g *gin.RouterGroup) {
	g.POST("/pages/:id/check-text", a.respond(200, a.checkText))
}

func (a *API) authorizeTextChecks(c *gin.Context) (bool, error) {
	if c.Request.Method+" "+c.FullPath() != "POST /api/pages/:id/check-text" {
		return false, nil
	}
	ctx := c.Request.Context()
	scope, err := a.Access.Resolve(ctx, iam.Resource{Kind: iam.ResourcePage, ID: requestID(c.Param("id"))})
	if err != nil {
		return true, err
	}
	capabilities, err := a.Access.Capability(ctx, serverActor(c), scope, iam.EditTranslation)
	if err != nil {
		return true, err
	}
	if !slices.Contains(capabilities.Permissions, iam.ReadPage) {
		return true, forbidden()
	}
	return true, nil
}

type checkLineResponse struct {
	SourceID      int64   `json:"source_id,string"`
	Source        string  `json:"source"`
	TranslationID int64   `json:"translation_id,string"`
	Target        string  `json:"target"`
	CheckedSource *string `json:"checked_source,omitempty"`
	CheckedTarget *string `json:"checked_target,omitempty"`
}
type checkDraftRequest struct {
	SourceID int64   `json:"source_id,string"`
	Source   *string `json:"source,omitempty"`
	Target   *string `json:"target,omitempty"`
}
type checkFindingResponse struct {
	SourceID    int64  `json:"source_id,string"`
	Kind        string `json:"kind"`
	Before      string `json:"before"`
	After       string `json:"after"`
	Reason      string `json:"reason"`
	Replacement string `json:"replacement"`
}
type checkResponse struct {
	PageID          int64                  `json:"page_id,string"`
	TermBaseID      int64                  `json:"term_base_id,string"`
	TermBaseVersion int64                  `json:"term_base_version"`
	Lines           []checkLineResponse    `json:"lines"`
	Findings        []checkFindingResponse `json:"findings"`
	Skipped         struct {
		Missing int `json:"missing"`
		Blank   int `json:"blank"`
		Stale   int `json:"stale"`
	} `json:"skipped"`
	Filtered          int  `json:"filtered"`
	GlossaryTruncated bool `json:"glossary_truncated"`
}

func (a *API) checkText(c *gin.Context) (any, error) {
	in, err := decode[struct {
		PageID int64               `json:"page_id,string"`
		Drafts []checkDraftRequest `json:"drafts"`
	}](c)
	if err != nil {
		return nil, err
	}
	if in.PageID != requestID(c.Param("id")) {
		return nil, invalid("page_id does not match the requested page")
	}
	if err := requireID(in.PageID); err != nil {
		return nil, err
	}
	drafts := mapItems(in.Drafts, func(v checkDraftRequest) automation.CheckDraft {
		return automation.CheckDraft{SourceID: v.SourceID, Source: v.Source, Target: v.Target}
	})
	report, err := a.TextChecks.Check(c.Request.Context(), automation.CheckRequest{PageID: in.PageID, Drafts: drafts})
	if err != nil {
		return nil, err
	}
	slog.Info("Text check completed", "page_id", report.PageID, "lines", len(report.Lines), "drafts", len(drafts),
		"suggestions", len(report.Findings), "filtered", report.Filtered)
	out := checkResponse{PageID: report.PageID, TermBaseID: report.TermBaseID, TermBaseVersion: report.TermBaseVersion, Filtered: report.Filtered, GlossaryTruncated: report.GlossaryTruncated}
	out.Lines = mapItems(report.Lines, func(v automation.CheckLine) checkLineResponse {
		return checkLineResponse{SourceID: v.SourceID, Source: v.Source, TranslationID: v.TranslationID, Target: v.Target, CheckedSource: v.CheckedSource, CheckedTarget: v.CheckedTarget}
	})
	out.Findings = mapItems(report.Findings, func(v automation.CheckFinding) checkFindingResponse {
		return checkFindingResponse{v.SourceID, v.Kind, v.Before, v.After, v.Reason, v.Replacement}
	})
	out.Skipped.Missing, out.Skipped.Blank, out.Skipped.Stale = report.Skipped.Missing, report.Skipped.Blank, report.Skipped.Stale
	return out, nil
}
