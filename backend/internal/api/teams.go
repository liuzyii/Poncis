package api

import (
	"errors"

	"github.com/gin-gonic/gin"

	"poncis/backend/internal/biz"
	biziam "poncis/backend/internal/biz/iam"
)

type teamResponse struct {
	ID          int64  `json:"id,string"`
	Name        string `json:"name"`
	Description string `json:"description"`
	JoinPolicy  string `json:"join_policy"`
	Version     int64  `json:"version"`
}

func teamView(value biziam.Team) teamResponse {
	return teamResponse{ID: value.ID, Name: value.Name, Description: value.Description, JoinPolicy: value.JoinPolicy, Version: value.Version}
}

// registerTeams owns the team routes that read, create and edit teams.
func (a *API) registerTeams(g *gin.RouterGroup) {
	g.GET("/me/team", a.respond(200, signedIn, a.currentTeam))
	g.GET("/teams", a.respond(200, signedIn, a.listTeams))
	g.POST("/teams", a.respond(201, signedIn, a.createTeam))
	g.GET("/teams/:id", a.respond(200, a.requirePermission(biziam.ResourceTeam, biziam.ReadProject), a.readTeam))
	g.PATCH("/teams/:id", a.respond(200, a.requirePermission(biziam.ResourceTeam, biziam.ManageProject), a.editTeam))
}

// currentTeam answers the working team of the caller. Having no current team is a normal answer,
// so a missing membership is published as an empty body rather than an error.
func (a *API) currentTeam(c *gin.Context) (any, error) {
	selected := requestID(c.Query("team_id"))
	team, err := a.Teams.CurrentTeam(c.Request.Context(), serverActor(c), selected)
	if err != nil {
		var failure *biz.Error
		if errors.As(err, &failure) && failure.Code == biz.CodeNotFound {
			return nil, nil
		}
		return nil, err
	}
	return teamView(team), nil
}

// listTeams pages the teams the server-side viewer may see.
func (a *API) listTeams(c *gin.Context) (any, error) {
	return pageResponse(c, func(page biz.Page) (biz.PageResult[biziam.Team], error) {
		return a.Teams.Teams(c.Request.Context(), serverActor(c), page)
	}, teamView)
}

// readTeam returns one team.
func (a *API) readTeam(c *gin.Context) (any, error) {
	team, err := a.Teams.Team(c.Request.Context(), requestID(c.Param("id")))
	if err != nil {
		return nil, err
	}
	return teamView(team), nil
}

// createTeam stores one team from the request body; the creator comes from the session.
func (a *API) createTeam(c *gin.Context) (any, error) {
	in, err := decode[struct {
		Name        string `json:"name"`
		Description string `json:"description"`
	}](c)
	if err != nil {
		return nil, err
	}
	team, err := a.Teams.Create(c.Request.Context(), serverActor(c), biziam.TeamDraft{Name: in.Name, Description: in.Description})
	if err != nil {
		return nil, err
	}
	return teamView(team), nil
}

// editTeam merges the supplied metadata into one team with an explicit expected version.
func (a *API) editTeam(c *gin.Context) (any, error) {
	in, err := decode[struct {
		Name            *string `json:"name"`
		Description     *string `json:"description"`
		JoinPolicy      *string `json:"join_policy"`
		ExpectedVersion *int64  `json:"expected_version"`
	}](c)
	if err != nil {
		return nil, err
	}
	expected, err := requiredVersion(in.ExpectedVersion, false)
	if err != nil {
		return nil, err
	}
	team, err := a.Teams.Edit(c.Request.Context(), biziam.TeamEdit{
		ID:              requestID(c.Param("id")),
		Name:            in.Name,
		Description:     in.Description,
		JoinPolicy:      in.JoinPolicy,
		ExpectedVersion: expected,
	})
	if err != nil {
		return nil, err
	}
	return teamView(team), nil
}
