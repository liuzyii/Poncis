package api

import (
	"github.com/gin-gonic/gin"

	biziam "poncis/backend/internal/biz/iam"
)

func (a *API) authorizeTermBaseFilter(c *gin.Context) error {
	teamID := requestID(c.Query("team_id"))
	if teamID == 0 {
		return nil
	}
	scope, err := a.Access.Resolve(c.Request.Context(), biziam.Resource{Kind: biziam.ResourceTeam, ID: teamID})
	if err != nil {
		return err
	}
	return a.Access.RequireTeamMember(c.Request.Context(), serverActor(c), scope, "")
}

func (a *API) authorizeProjectTerms(c *gin.Context) error {
	scope, err := a.Access.Resolve(c.Request.Context(), biziam.Resource{Kind: biziam.ResourceProject, ID: requestID(c.Param("id"))})
	if err != nil {
		return err
	}
	permission := ""
	if requestID(c.Query("page_id")) != 0 {
		permission = biziam.ReadPage
	}
	return a.Access.RequireTeamMember(c.Request.Context(), serverActor(c), scope, permission)
}
