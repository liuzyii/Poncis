package api

import (
	"log/slog"

	"github.com/gin-gonic/gin"
)

// authorize dispatches each declared route to exactly one owning entry policy.
// No fallback can query a database or silently admit an undeclared route.
func (a *API) authorize() gin.HandlerFunc {
	policies := []func(*gin.Context) (bool, error){
		a.authorizeIdentity, a.authorizeEditing, a.authorizeDocuments, a.authorizeTerminology,
		a.authorizeTeams, a.authorizeManagement, a.authorizeProjectReads, a.authorizeProjectConfig,
		a.authorizeProjectCreation, a.authorizeRequestReads, a.authorizeRequestWrites,
		a.authorizeDeliveryDomain, a.authorizeAutomation, a.authorizeTextChecks, a.authorizeTasks,
	}
	return func(c *gin.Context) {
		for _, policy := range policies {
			handled, err := policy(c)
			if err != nil {
				a.fail(c, err)
				return
			}
			if handled {
				c.Next()
				return
			}
		}
		slog.Error("route without an entry policy", "route", c.Request.Method+" "+c.FullPath())
		a.fail(c, forbidden())
	}
}
