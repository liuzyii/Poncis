package tasks

import (
	"time"
)

// WorkRun is the durable business operation admitted by a user. It owns
// execution tasks but carries no execution state, attempt counter, result or
// asset. Concrete workflow facts live in the workflow package.
type WorkRun struct {
	ID           int64
	Kind         string
	Scope        string
	ProjectSetID int64
	ProjectID    int64
	PageID       int64
	InitiatedBy  int64
	RetryCount   int
	Cancelled    bool
	CreatedAt    time.Time
}

// TaskItem is the immutable target snapshot frozen with an execution task.
// project_id/page_id are historical identities; display_name survives live
// resource deletion.
type TaskItem struct {
	ID          int64
	RunID       int64
	TaskID      int64
	Ordinal     int
	ProjectID   int64
	PageID      int64
	DisplayName string
	SkipReason  string
}
