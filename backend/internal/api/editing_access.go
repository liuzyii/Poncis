package api

import (
	"github.com/gin-gonic/gin"

	"poncis/backend/internal/biz/iam"
)

func (a *API) registerEditing(g *gin.RouterGroup) {
	g.POST("/projects/:id/edits", a.respond(200, a.saveEdits))
	g.DELETE("/sources/:id", a.respond(204, a.deleteSource))
	g.GET("/sources/:id/translations", a.respond(200, a.listTranslations))
	g.POST("/sources/:id/translations/:recordId/restore", a.respond(200, a.restoreCurrentTranslation))
}

// editingPolicies declares one resource and capability per route. Proof rows are owned by their
// source, so every proof route names ResourceSource.
var editingPolicies = map[string]struct {
	resource   iam.ResourceKind
	permission string
}{
	"DELETE /api/sources/:id":                              {iam.ResourceSource, iam.EditSource},
	"GET /api/sources/:id/translations":                    {iam.ResourceSource, iam.ReadPage},
	"POST /api/sources/:id/translations/:recordId/restore": {iam.ResourceSource, iam.EditTranslation},
	"GET /api/sources/:id/proofs":                          {iam.ResourceSource, iam.ReadPage},
	"POST /api/sources/:id/proofs/:recordId/restore":       {iam.ResourceSource, iam.Select},
}

// authorizeEditing resolves the real resource scope and makes one entry decision.
func (a *API) authorizeEditing(c *gin.Context) (bool, error) {
	if handled, err := a.authorizeSave(c); handled {
		return true, err
	}
	route := c.Request.Method + " " + c.FullPath()
	policy, handled := editingPolicies[route]
	if !handled {
		return false, nil
	}
	ctx := c.Request.Context()
	scope, err := a.Access.Resolve(ctx, iam.Resource{Kind: policy.resource, ID: requestID(c.Param("id"))})
	if err != nil {
		return true, err
	}
	// The declared permission of the same route table decides the capability; nothing here reads
	// the actor's account again, and no client-supplied team or admin flag is consulted.
	err = a.Access.Authorize(ctx, serverActor(c), scope, policy.permission)
	return true, err
}
