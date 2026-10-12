package api

import (
	"encoding/base64"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/terminology"
)

type termBaseResponse struct {
	ID             int64     `json:"id,string"`
	ProjectSetID   int64     `json:"project_set_id,string"`
	SourceLanguage string    `json:"source_language"`
	TargetLanguage string    `json:"target_language"`
	EditTime       time.Time `json:"edit_time"`
	Version        int64     `json:"version"`
}
type termResponse struct {
	ID             int64     `json:"id,string"`
	TermBaseID     int64     `json:"term_base_id,string"`
	Source         string    `json:"source"`
	Target         string    `json:"target"`
	Tip            string    `json:"tip"`
	Origin         int       `json:"origin"`
	LastEditorName string    `json:"last_editor_name"`
	EditTime       time.Time `json:"edit_time"`
	CreatedAt      time.Time `json:"created_at"`
	Version        int64     `json:"version"`
}
type termContextResponse struct {
	Enabled bool               `json:"enabled"`
	Bases   []termBaseResponse `json:"bases"`
	Terms   []termResponse     `json:"terms"`
}
type termRequest struct {
	Source          string `json:"source"`
	Target          string `json:"target"`
	Tip             string `json:"tip"`
	ExpectedVersion int64  `json:"expected_version"`
}

type termCreateRequest struct {
	Source string `json:"source"`
	Target string `json:"target"`
	Tip    string `json:"tip"`
}

func termBaseView(value terminology.Base) termBaseResponse {
	return termBaseResponse{
		ID:             value.ID,
		ProjectSetID:   value.ProjectSetID,
		SourceLanguage: value.SourceLanguage,
		TargetLanguage: value.TargetLanguage,
		EditTime:       value.EditTime,
		Version:        value.Version,
	}
}

func termView(value terminology.Term) termResponse {
	return termResponse{
		ID:             value.ID,
		TermBaseID:     value.TermBaseID,
		Source:         value.Source,
		Target:         value.Target,
		Tip:            value.Tip,
		Origin:         value.Origin,
		LastEditorName: value.LastEditorName,
		EditTime:       value.EditTime,
		CreatedAt:      value.CreatedAt,
		Version:        value.Version,
	}
}

// termContextView keeps the existing shape: the flags, one bank and a non-nil term array.
func termContextView(value terminology.TermContext) termContextResponse {
	bases := mapItems(value.Bases, termBaseView)
	terms := mapItems(value.Terms, termView)
	return termContextResponse{Enabled: true, Bases: bases, Terms: terms}
}

// registerTerminology owns the shared work terminology routes.
func (a *API) registerTerminology(g *gin.RouterGroup) {
	g.GET("/term-bases", a.respond(200, a.listTermBases))
	g.GET("/project-sets/:id/term-base", a.respond(200, a.workTermBase))
	g.GET("/term-bases/:id/terms", a.respond(200, a.listTerms))
	g.POST("/term-bases/:id/terms", a.respond(201, a.addTerm))
	g.PATCH("/terms/:id", a.respond(200, a.editTerm))
	g.DELETE("/terms/:id", a.respond(200, a.editTerm))
	g.GET("/terms/:id/history", a.respond(200, a.termHistory))
	g.GET("/projects/:id/terms", a.respond(200, a.projectTerms))
}

// listTermBases pages the shared banks the actor may see; a narrowed team was already authorized.
func (a *API) listTermBases(c *gin.Context) (any, error) {
	return pageResponse(c, func(page biz.Page) (biz.PageResult[terminology.Base], error) {
		return a.Terms.Bases(c.Request.Context(), serverActor(c), requestID(c.Query("team_id")), page)
	}, termBaseView)
}

// workTermBase reads the single bank a work owns.
func (a *API) workTermBase(c *gin.Context) (any, error) {
	base, err := a.Terms.BaseForSet(c.Request.Context(), requestID(c.Param("id")))
	if err != nil {
		return nil, err
	}
	return termBaseView(base), nil
}

// listTerms pages one bank newest first. The cursor keeps its existing encoded form, and the
// service returns one record beyond the page for this adapter to trim and publish.
func (a *API) listTerms(c *gin.Context) (any, error) {
	limit, err := pageLimit(c)
	if err != nil {
		return nil, err
	}
	var after *terminology.Cursor
	if raw := c.Query("after"); raw != "" {
		decoded, err := base64.RawURLEncoding.DecodeString(raw)
		parts := strings.Split(string(decoded), "|")
		if err != nil || len(parts) != 2 || !validID(parts[1]) {
			return nil, invalid("Invalid term cursor")
		}
		stamp, err := time.Parse(time.RFC3339Nano, parts[0])
		if err != nil {
			return nil, invalid("Invalid term cursor")
		}
		after = &terminology.Cursor{CreatedAt: stamp, ID: requestID(parts[1])}
	}
	terms, err := a.Terms.Terms(c.Request.Context(), requestID(c.Param("id")), terminology.Query{After: after, Limit: limit})
	if err != nil {
		return nil, err
	}
	if len(terms) > limit {
		terms = terms[:limit]
		last := terms[len(terms)-1]
		c.Header("X-Next-Cursor", base64.RawURLEncoding.EncodeToString([]byte(last.CreatedAt.Format(time.RFC3339Nano)+"|"+strconv.FormatInt(last.ID, 10))))
	}
	return mapItems(terms, termView), nil
}

// addTerm stores one human term in the named bank. Creation takes exactly the three text fields,
// so a field that only belongs to an update is refused as unknown input.
func (a *API) addTerm(c *gin.Context) (any, error) {
	in, err := decode[termCreateRequest](c)
	if err != nil {
		return nil, err
	}
	term, err := a.Terms.Add(c.Request.Context(), serverActor(c), terminology.AddCommand{
		BaseID: requestID(c.Param("id")),
		Draft:  terminology.Draft{Source: in.Source, Target: in.Target, Tip: in.Tip},
	})
	if err != nil {
		return nil, err
	}
	return termView(term), nil
}

// editTerm changes a term with PATCH and removes it with DELETE; both need the stored version.
func (a *API) editTerm(c *gin.Context) (any, error) {
	in, err := decode[termRequest](c)
	if err != nil {
		return nil, err
	}
	if in.ExpectedVersion < 1 {
		return nil, invalid("expected_version required")
	}
	term, err := a.Terms.Edit(c.Request.Context(), serverActor(c), terminology.EditCommand{
		ID:              requestID(c.Param("id")),
		Draft:           terminology.Draft{Source: in.Source, Target: in.Target, Tip: in.Tip},
		ExpectedVersion: in.ExpectedVersion,
		Remove:          c.Request.Method == http.MethodDelete,
	})
	if err != nil {
		return nil, err
	}
	return termView(term), nil
}

// projectTerms returns the bank of one project with the terms of one page's live text.
func (a *API) projectTerms(c *gin.Context) (any, error) {
	context, err := a.Terms.Context(c.Request.Context(), requestID(c.Param("id")), requestID(c.Query("target_id")), requestID(c.Query("file_id")))
	if err != nil {
		return nil, err
	}
	return termContextView(context), nil
}
