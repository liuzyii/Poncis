package api

import (
	"errors"
	"log/slog"
	"time"

	"github.com/gin-gonic/gin"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/tasks"
)

// taskResponseMeta is the shared public lifecycle projection for background tasks.
// Concrete task responses embed it so their JSON stays flat.
type taskResponseMeta struct {
	ID           int64      `json:"id,string"`
	ProjectID    int64      `json:"project_id,string"`
	Status       string     `json:"status"`
	RetryCount   int        `json:"retry_count"`
	StorageBytes int64      `json:"storage_bytes"`
	QueuedAt     time.Time  `json:"queued_at"`
	StartedAt    *time.Time `json:"started_at"`
	FinishedAt   *time.Time `json:"finished_at"`
}

func publicTaskMeta(meta tasks.Metadata) taskResponseMeta {
	return taskResponseMeta{ID: meta.ID, ProjectID: meta.ProjectID, Status: meta.Status,
		RetryCount: meta.RetryCount, StorageBytes: meta.StorageBytes,
		QueuedAt: meta.QueuedAt, StartedAt: meta.StartedAt, FinishedAt: meta.FinishedAt}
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
