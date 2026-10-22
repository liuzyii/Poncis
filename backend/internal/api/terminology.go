package api

import (
	"encoding/base64"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/iam"
	"poncis/backend/internal/biz/terminology"
)

type termBaseResponse struct {
	ID             int64  `json:"id,string"`
	ProjectSetID   int64  `json:"project_set_id,string"`
	SourceLanguage string `json:"source_language"`
	TargetLanguage string `json:"target_language"`
	Version        int64  `json:"version"`
}

type termResponse struct {
	ID                int64     `json:"id,string"`
	TermBaseID        int64     `json:"term_base_id,string"`
	Source            string    `json:"source"`
	Target            string    `json:"target"`
	Tip               string    `json:"tip"`
	Type              int       `json:"type"`
	SourceProjectName string    `json:"source_project_name"`
	CreatedBy         *int64    `json:"created_by,string"`
	CreatorName       string    `json:"creator_name"`
	CreatedAt         time.Time `json:"created_at"`
}

type termContextResponse struct {
	Base  termBaseResponse `json:"base"`
	Terms []termResponse   `json:"terms"`
}

type termRequest struct {
	Source string `json:"source"`
	Target string `json:"target"`
	Tip    string `json:"tip"`
	Type   int    `json:"type"`
}

type termCreateRequest struct {
	termRequest
	SourceProjectID string `json:"source_project_id"`
}

func termBaseView(value terminology.Base) termBaseResponse { return termBaseResponse(value) }

func termView(value terminology.Term) termResponse { return termResponse(value) }

// termContextView publishes the work's single bank with a non-nil term array.
func termContextView(value terminology.TermContext) termContextResponse {
	return termContextResponse{Base: termBaseView(value.Base), Terms: mapItems(value.Terms, termView)}
}

// registerTerminology owns the shared work terminology routes.
func (a *API) registerTerminology(g *gin.RouterGroup) {
	g.GET("/term-bases", a.respond(200, a.authorizeTeamFilter(false), a.listTermBases))
	g.GET("/project-sets/:id/term-base", a.respond(200, a.requirePermission(iam.ResourceProjectSet, iam.ReadProject), a.workTermBase))
	g.GET("/term-bases/:id/terms", a.respond(200, a.requireMember(iam.ResourceTermBase), a.listTerms))
	g.POST("/term-bases/:id/terms", a.respond(201, a.requireMember(iam.ResourceTermBase), a.addTerm))
	g.PATCH("/terms/:id", a.respond(200, a.requireMember(iam.ResourceTerm), a.editTerm))
	g.DELETE("/terms/:id", a.respond(200, a.requireMember(iam.ResourceTerm), a.editTerm))
	g.GET("/terms/:id/history", a.respond(200, a.requireMember(iam.ResourceTerm), a.termHistory))
	g.GET("/projects/:id/terms", a.respond(200, a.authorizeProjectTerms, a.projectTerms))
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

// addTerm stores one human term in the named bank. A selected source chapter is
// resolved by the service; the client cannot supply its historical name directly.
func (a *API) addTerm(c *gin.Context) (any, error) {
	in, err := decode[termCreateRequest](c)
	if err != nil {
		return nil, err
	}
	if in.SourceProjectID != "" && !validID(in.SourceProjectID) {
		return nil, invalid("Invalid source project")
	}
	term, err := a.Terms.Add(c.Request.Context(), serverActor(c), terminology.AddCommand{
		BaseID:          requestID(c.Param("id")),
		SourceProjectID: requestID(in.SourceProjectID),
		Draft:           terminology.Draft(in.termRequest),
	})
	if err != nil {
		return nil, err
	}
	return termView(term), nil
}

// editTerm appends a saved value with PATCH and removes the whole natural group with DELETE. The
// record identifier is the current token of its group; no stored version is consulted and DELETE
// needs no request body.
func (a *API) editTerm(c *gin.Context) (any, error) {
	in := termRequest{}
	if c.Request.Method == http.MethodPatch {
		decoded, err := decode[termRequest](c)
		if err != nil {
			return nil, err
		}
		in = decoded
	}
	term, err := a.Terms.Edit(c.Request.Context(), serverActor(c), terminology.EditCommand{
		ID:     requestID(c.Param("id")),
		Draft:  terminology.Draft(in),
		Remove: c.Request.Method == http.MethodDelete,
	})
	if err != nil {
		return nil, err
	}
	return termView(term), nil
}

// projectTerms returns the shared bank of one project; clients match the visible originals locally.
func (a *API) projectTerms(c *gin.Context) (any, error) {
	context, err := a.Terms.Context(c.Request.Context(), requestID(c.Param("id")))
	if err != nil {
		return nil, err
	}
	return termContextView(context), nil
}

func (a *API) authorizeProjectTerms(c *gin.Context) error {
	scope, err := a.Access.Resolve(c.Request.Context(), iam.Resource{Kind: iam.ResourceProject, ID: requestID(c.Param("id"))})
	if err != nil {
		return err
	}
	permission := ""
	if requestID(c.Query("page_id")) != 0 {
		permission = iam.ReadPage
	}
	return a.Access.RequireTeamMember(c.Request.Context(), serverActor(c), scope, permission)
}

// termHistory lists every retained record of the term's natural group, oldest first. History is
// the same Term record shape as the current list; there is no separate snapshot DTO.
func (a *API) termHistory(c *gin.Context) (any, error) {
	rows, err := a.Terms.History(c.Request.Context(), requestID(c.Param("id")))
	if err != nil {
		return nil, err
	}
	return mapItems(rows, termView), nil
}
