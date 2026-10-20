package data

import (
	"context"
	"errors"
	"time"

	"github.com/riverqueue/river"

	"poncis/backend/internal/biz/automation"
)

type TermTasksArgs struct {
	GroupID int64 `json:"group_id,string"`
}

func (TermTasksArgs) Kind() string { return "term_tasks" }

type TermTasksWorker struct {
	river.WorkerDefaults[TermTasksArgs]
	Service *automation.TermTaskService
}

func (*TermTasksWorker) Timeout(*river.Job[TermTasksArgs]) time.Duration { return 10 * time.Minute }

func (w *TermTasksWorker) Work(ctx context.Context, job *river.Job[TermTasksArgs]) error {
	err := w.Service.Run(ctx, job.Args.GroupID)
	if errors.Is(err, automation.ErrTermTaskYield) {
		return river.JobSnooze(5 * time.Second)
	}
	if err != nil && job.Attempt >= job.MaxAttempts {
		receipt, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if closeErr := w.Service.FailGroup(receipt, job.Args.GroupID); closeErr != nil {
			if errors.Is(closeErr, automation.ErrTermTaskYield) {
				return river.JobSnooze(5 * time.Second)
			}
			return errors.Join(err, closeErr)
		}
	}
	return err
}
