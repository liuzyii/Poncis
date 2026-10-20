package data

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"poncis/backend/internal/biz/delivery"

	"github.com/riverqueue/river"
)

type ExportArgs struct {
	TaskID int64 `json:"task_id,string"`
}

type ExportCleanupArgs struct {
	TaskID   int64              `json:"task_id,string"`
	Location delivery.ObjectRef `json:"location"`
}

func (ExportCleanupArgs) Kind() string { return "export_cleanup" }

type ExportCleanupWorker struct {
	river.WorkerDefaults[ExportCleanupArgs]
	Service *delivery.ExportService
}

func (w *ExportCleanupWorker) Work(ctx context.Context, job *river.Job[ExportCleanupArgs]) error {
	if job.Args.TaskID <= 0 || !validExportCleanupLocation(job.Args.Location) {
		return river.JobCancel(fmt.Errorf("invalid export cleanup input"))
	}
	err := w.Service.Cleanup(ctx, job.Args.TaskID, job.Args.Location)
	if errors.Is(err, delivery.ErrExportYield) {
		return river.JobSnooze(5 * time.Second)
	}
	if err != nil && job.Attempt >= job.MaxAttempts {
		slog.WarnContext(ctx, "export cleanup deferred", "task_id", job.Args.TaskID)
		return river.JobSnooze(time.Minute)
	}
	return err
}

func (ExportArgs) Kind() string { return "export" }

type ExportWorker struct {
	river.WorkerDefaults[ExportArgs]
	Service *delivery.ExportService
}

func (w *ExportWorker) Work(ctx context.Context, job *river.Job[ExportArgs]) error {
	err := finishRemovedTask(w.Service.Run(ctx, job.Args.TaskID), func() error {
		_, err := w.Service.Get(ctx, job.Args.TaskID)
		return err
	})
	if errors.Is(err, delivery.ErrExportYield) {
		return river.JobSnooze(5 * time.Second)
	}
	if err != nil && job.Attempt >= job.MaxAttempts {
		receipt, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if settleErr := w.Service.SettleFailure(receipt, job.Args.TaskID); settleErr != nil {
			slog.WarnContext(ctx, "export failure settlement deferred", "task_id", job.Args.TaskID)
			return river.JobSnooze(time.Minute)
		}
	}
	return err
}
