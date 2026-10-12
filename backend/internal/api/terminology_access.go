package api

import (
	"github.com/gin-gonic/gin"

	biziam "poncis/backend/internal/biz/iam"
)

// authorizeTerminology explicitly declares the membership policy of the migrated terminology
// routes. Resource ownership is resolved by Access; handlers never load roles or databases.
func (a *API) authorizeTerminology(c *gin.Context) (bool, error) {
	route := c.Request.Method + " " + c.FullPath()
	if route != "GET /api/term-bases" &&
		route != "GET /api/project-sets/:id/term-base" &&
		route != "GET /api/term-bases/:id/terms" &&
		route != "POST /api/term-bases/:id/terms" &&
		route != "PATCH /api/terms/:id" &&
		route != "DELETE /api/terms/:id" &&
		route != "GET /api/terms/:id/history" &&
		route != "GET /api/projects/:id/terms" {
		return false, nil
	}
	actor := serverActor(c)
	ctx := c.Request.Context()
	switch route {
	case "GET /api/term-bases":
		teamID := requestID(c.Query("team_id"))
		if teamID == 0 {
			// Without a narrowed team the service itself filters by the server actor.
			return true, nil
		}
		scope, err := a.Access.Resolve(ctx, biziam.Resource{Kind: biziam.ResourceTeam, ID: teamID})
		if err != nil {
			return true, err
		}
		return true, a.Access.RequireTeamMember(ctx, actor, scope, "")
	case "GET /api/project-sets/:id/term-base":
		// The work resolves to its team, and this entry keeps the capability the route always
		// declared: one snapshot decides active membership and project reading together.
		scope, err := a.Access.Resolve(ctx, biziam.Resource{Kind: biziam.ResourceProjectSet, ID: requestID(c.Param("id"))})
		if err != nil {
			return true, err
		}
		return true, a.Access.Authorize(ctx, actor, scope, biziam.ReadProject)
	case "GET /api/term-bases/:id/terms", "POST /api/term-bases/:id/terms":
		scope, err := a.Access.Resolve(ctx, biziam.Resource{Kind: biziam.ResourceTermBase, ID: requestID(c.Param("id"))})
		if err != nil {
			return true, err
		}
		return true, a.Access.RequireTeamMember(ctx, actor, scope, "")
	case "PATCH /api/terms/:id", "DELETE /api/terms/:id", "GET /api/terms/:id/history":
		// Editing a term needs the same membership as reading its bank; no extra capability is
		// invented for it.
		scope, err := a.Access.Resolve(ctx, biziam.Resource{Kind: biziam.ResourceTerm, ID: requestID(c.Param("id"))})
		if err != nil {
			return true, err
		}
		return true, a.Access.RequireTeamMember(ctx, actor, scope, "")
	default:
		targetID := requestID(c.Query("target_id"))
		if err := requireID(targetID); err != nil {
			return true, err
		}
		fileID := requestID(c.Query("file_id"))
		scope, err := a.Access.Resolve(ctx, biziam.Resource{Kind: biziam.ResourceProject, ID: requestID(c.Param("id"))})
		if err != nil {
			return true, err
		}
		// A page reference needs file reading as well, decided from the same membership snapshot.
		permission := ""
		if fileID != 0 {
			permission = biziam.ReadFile
		}
		return true, a.Access.RequireTeamMember(ctx, actor, scope, permission)
	}
}
