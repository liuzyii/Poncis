package api

import (
	"github.com/gin-gonic/gin"
)

// listTranslations returns the retained saved texts of one source, newest first.
func (a *API) listTranslations(c *gin.Context) (any, error) {
	rows, err := a.Editing.Translations(c.Request.Context(), requestID(c.Param("id")))
	if err != nil {
		return nil, err
	}
	return mapItems(rows, translationDTO), nil
}
