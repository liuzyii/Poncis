package api

import (
	"errors"
	"log/slog"

	"github.com/gin-gonic/gin"

	"poncis/backend/internal/biz"
)

var businessStatuses = map[biz.Code]int{
	biz.CodeInvalid:      400,
	biz.CodeNotFound:     404,
	biz.CodeConflict:     409,
	biz.CodeForbidden:    403,
	biz.CodeUnauthorized: 401,
	biz.CodeUnavailable:  503,
}

// mapItems is the HTTP projection boundary. Empty input is an empty JSON array,
// including when a repository returned a nil slice.
func mapItems[T, R any](values []T, view func(T) R) []R {
	result := make([]R, len(values))
	for i, value := range values {
		result[i] = view(value)
	}
	return result
}

func (a *API) fail(c *gin.Context, err error) {
	// A business failure already carries its code and a safe message; only the status is chosen here.
	var business *biz.Error
	if errors.As(err, &business) {
		if status := businessStatuses[business.Code]; status != 0 {
			if status == 503 && business.Cause != nil {
				slog.Error("Service request failed", "method", c.Request.Method, "path", c.FullPath(), "error", business.Cause)
			}
			code := string(business.Code)
			if business.Reason != "" {
				code = business.Reason
			}
			c.AbortWithStatusJSON(status, gin.H{"error": gin.H{"code": code, "message": business.Message}})
			return
		}
	}
	var transport *HTTPError
	if errors.As(err, &transport) {
		c.AbortWithStatusJSON(transport.Status, gin.H{"error": gin.H{"code": transport.Code, "message": transport.Message}})
		return
	}
	slog.Error("HTTP request failed", "method", c.Request.Method, "path", c.FullPath(), "error", err)
	c.AbortWithStatusJSON(500, gin.H{"error": gin.H{"code": "internal_error", "message": "Internal server error"}})
}
func (a *API) respond(status int, fn endpoint) gin.HandlerFunc {
	return func(c *gin.Context) {
		v, err := fn(c)
		if err != nil {
			a.fail(c, err)
			return
		}
		if status == 204 {
			c.Status(status)
		} else {
			c.JSON(status, v)
		}
	}
}
