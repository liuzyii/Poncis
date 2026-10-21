package api

import (
	"context"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/automation"
	"poncis/backend/internal/biz/tasks"
)

// Config contains only HTTP settings; database and provider configuration never enter api.
type Config struct {
	PublicURL   string
	UploadLimit int64
}

// EventSource delivers committed invalidations without exposing a database or listener handle.
type EventSource interface {
	Subscribe(int64) (<-chan biz.Event, func())
}

// TaskResultSource delivers ephemeral results only to their initiating user.
type TaskResultSource[T any] interface {
	Result(context.Context, tasks.Metadata) (T, bool, error)
	Subscribe(projectID, actorID int64) (<-chan T, func())
}
type PrefillResultSource = TaskResultSource[automation.PrefillTask]
type AnalysisResultSource = TaskResultSource[automation.AnalysisTask]

type Readiness func(context.Context) error

// HTTPError represents a transport concern such as request throttling, never a domain rule.
type HTTPError struct {
	Status  int
	Code    string
	Message string
}

func (e *HTTPError) Error() string { return e.Message }
