package api

import (
	"errors"
	"log/slog"
	"strconv"

	"github.com/gin-gonic/gin"

	"poncis/backend/internal/biz"
)

// HTTPError represents a transport concern such as request throttling.
type HTTPError struct {
	Status  int
	Code    string
	Message string
}

func (e *HTTPError) Error() string { return e.Message }

func invalid(message string) error { return &biz.Error{Code: biz.CodeInvalid, Message: message} }
func notFound() error              { return &biz.Error{Code: biz.CodeNotFound, Message: "Not found"} }
func forbidden() error             { return &biz.Error{Code: biz.CodeForbidden, Message: "Permission denied"} }
func unauthorized() error {
	return &biz.Error{Code: biz.CodeUnauthorized, Message: "Authentication required"}
}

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

func pageResponse[T, R any](c *gin.Context, read func(biz.Page) (biz.PageResult[T], error), view func(T) R) ([]R, error) {
	limit, err := pageLimit(c)
	if err != nil {
		return nil, err
	}
	page := biz.Page{Limit: limit}
	if raw := c.Query("after"); raw != "" {
		if !validID(raw) {
			return nil, invalid("Invalid cursor")
		}
		page.After = requestID(raw)
	}
	result, err := read(page)
	if err != nil {
		return nil, err
	}
	if result.NextCursor != 0 {
		c.Header("X-Next-Cursor", strconv.FormatInt(result.NextCursor, 10))
	}
	return mapItems(result.Items, view), nil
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
func (a *API) respond(status int, authorize authorization, fn endpoint) gin.HandlerFunc {
	response := a.publicResponse(status, fn)
	return func(c *gin.Context) {
		if authorize == nil {
			a.fail(c, forbidden())
			return
		}
		if err := signedIn(c); err != nil {
			a.fail(c, err)
			return
		}
		if err := authorize(c); err != nil {
			a.fail(c, err)
			return
		}
		response(c)
	}
}

func (a *API) publicResponse(status int, fn endpoint) gin.HandlerFunc {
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
