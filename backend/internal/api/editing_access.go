package api

import (
	"github.com/gin-gonic/gin"

	"poncis/backend/internal/biz/iam"
)

func (a *API) registerEditing(g *gin.RouterGroup) {
	g.POST("/projects/:id/edits", a.respond(200, a.authorizeSave, a.saveEdits))
	g.DELETE("/sources/:id", a.respond(204, a.requirePermission(iam.ResourceSource, iam.EditSource), a.deleteSource))
	g.GET("/sources/:id/translations", a.respond(200, a.requirePermission(iam.ResourceSource, iam.ReadPage), a.listTranslations))
	g.POST("/sources/:id/translations/:recordId/restore", a.respond(200, a.requirePermission(iam.ResourceSource, iam.EditTranslation), a.restoreCurrentTranslation))
}
