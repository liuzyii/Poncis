package api

import (
	"github.com/gin-gonic/gin"
)

// termHistory lists every retained record of the term's natural group, oldest first. History is
// the same Term record shape as the current list; there is no separate snapshot DTO.
func (a *API) termHistory(c *gin.Context) (any, error) {
	rows, err := a.Terms.History(c.Request.Context(), requestID(c.Param("id")))
	if err != nil {
		return nil, err
	}
	return mapItems(rows, termView), nil
}
