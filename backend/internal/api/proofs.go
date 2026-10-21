package api

import (
	"github.com/gin-gonic/gin"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/editing"
	"poncis/backend/internal/biz/iam"
)

// registerProofs exposes the retained proofreading records of one source. Its routes share the
// ordinary source entry policy; a saved record is named by its source and its own identity.
func (a *API) registerProofs(g *gin.RouterGroup) {
	g.GET("/sources/:id/proofs", a.respond(200, a.requirePermission(iam.ResourceSource, iam.ReadPage), a.listSourceProofs))
	g.POST("/sources/:id/proofs/:recordId/restore", a.respond(200, a.requirePermission(iam.ResourceSource, iam.Select), a.restoreProof))
}

// listSourceProofs lists the retained saved proofreading texts of one source, newest first.
func (a *API) listSourceProofs(c *gin.Context) (any, error) {
	values, err := a.Editing.Proofs(c.Request.Context(), requestID(c.Param("id")))
	if err != nil {
		return nil, err
	}
	return mapItems(values, proofDTO), nil
}

// restoreProof appends one saved proofreading record as the newest proofreading text of the same
// source. It never writes back to the translation.
func (a *API) restoreProof(c *gin.Context) (any, error) {
	value, err := a.Editing.RestoreProof(c.Request.Context(), biz.Actor{ID: actor(c).ID}, editing.RestoreProofCommand{
		SourceID: requestID(c.Param("id")),
		RecordID: requestID(c.Param("recordId")),
	})
	if err != nil {
		return nil, err
	}
	return proofDTO(value), nil
}
