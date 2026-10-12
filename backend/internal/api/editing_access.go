package api

import (
	"github.com/gin-gonic/gin"

	"poncis/backend/internal/biz/iam"
)

func (a *API) registerEditing(g *gin.RouterGroup) {
	g.GET("/sources/:id", a.respond(200, a.getSource))
	g.PATCH("/sources/:id", a.respond(200, a.editSource))
	g.GET("/sources/:id/history", a.respond(200, a.sourceHistory))
	g.GET("/sources/:id/translations", a.respond(200, a.listTranslations))
	g.PUT("/sources/:id/translation", a.respond(200, a.saveCurrentTranslation))
	g.GET("/translations/:id", a.respond(200, a.getTranslation))
	g.PATCH("/translations/:id", a.respond(200, a.editCurrentTranslation))
	for _, method := range []string{"PUT", "DELETE"} {
		g.Handle(method, "/translations/:id/selection", a.respond(200, a.proofreadTranslation))
	}
	g.GET("/translations/:id/history", a.respond(200, a.translationHistory))
	g.POST("/translations/:id/restore", a.respond(200, a.restoreCurrentTranslation))
}

var editingPolicies = map[string]struct {
	resource   iam.ResourceKind
	permission string
}{
	"GET /api/sources/:id":                   {iam.ResourceSource, iam.ReadFile},
	"PATCH /api/sources/:id":                 {iam.ResourceSource, iam.EditSource},
	"GET /api/sources/:id/history":           {iam.ResourceSource, iam.ReadFile},
	"GET /api/sources/:id/translations":      {iam.ResourceSource, iam.ReadFile},
	"PUT /api/sources/:id/translation":       {iam.ResourceSource, iam.EditTranslation},
	"GET /api/translations/:id":              {iam.ResourceTranslation, iam.ReadFile},
	"PATCH /api/translations/:id":            {iam.ResourceTranslation, iam.EditTranslation},
	"PUT /api/translations/:id/selection":    {iam.ResourceTranslation, iam.Select},
	"DELETE /api/translations/:id/selection": {iam.ResourceTranslation, iam.Select},
	"GET /api/translations/:id/history":      {iam.ResourceTranslation, iam.ReadFile},
	"POST /api/translations/:id/restore":     {iam.ResourceTranslation, iam.EditTranslation},
}

// authorizeEditing resolves the real resource scope and makes one entry decision.
func (a *API) authorizeEditing(c *gin.Context) (bool, error) {
	route := c.Request.Method + " " + c.FullPath()
	policy, handled := editingPolicies[route]
	if !handled {
		return false, nil
	}
	scope, err := a.Access.Resolve(c.Request.Context(), iam.Resource{Kind: policy.resource, ID: requestID(c.Param("id"))})
	if err != nil {
		return true, err
	}
	// The declared permission of the same route table decides the capability; nothing here reads
	// the actor's account again, and no client-supplied team or admin flag is consulted.
	err = a.Access.Authorize(c.Request.Context(), serverActor(c), scope, policy.permission)
	return true, err
}
