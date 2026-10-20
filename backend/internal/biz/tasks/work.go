package tasks

import (
	"context"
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

// ExecutionTask is the generic unit consumed by a Terminal. Kind, scope,
// project and result ownership are deliberately absent.
type ExecutionTask struct {
	ID         int64
	RunID      int64
	Status     string
	QueuedAt   time.Time
	StartedAt  *time.Time
	FinishedAt *time.Time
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

// Execution is the complete input handed to a Terminal.
type Execution struct {
	Task  ExecutionTask
	Run   WorkRun
	Items []TaskItem
}

// Terminal consumes one durable execution task. LLM and OSS are transport
// adapters behind a registered terminal, never task-domain fields.
type Terminal interface {
	Consume(context.Context, Execution) error
}
