package queue

import (
	"time"

	"poncis/backend/internal/biz/delivery"
)

// TaskArgs queues a page or export execution. Terminology queues its whole group.
type TaskArgs struct {
	TaskID int64 `json:"task_id,string"`
}

func (TaskArgs) Kind() string { return "task" }

type TermTasksArgs struct {
	GroupID int64 `json:"group_id,string"`
}

func (TermTasksArgs) Kind() string { return "term_tasks" }

type ExportCleanupArgs struct {
	TaskID   int64              `json:"task_id,string"`
	Location delivery.ObjectRef `json:"location"`
}

func (ExportCleanupArgs) Kind() string { return "export_cleanup" }

// Allow the page's provider work and the final result transaction to finish.
const pageTimeout = 7 * time.Minute
