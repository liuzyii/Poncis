package queue

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/riverqueue/river"

	"poncis/backend/internal/biz/delivery"
)

type ExportCleanupWorker struct {
	river.WorkerDefaults[ExportCleanupArgs]
	Service *delivery.ExportService
}

func (w *ExportCleanupWorker) Work(ctx context.Context, job *river.Job[ExportCleanupArgs]) error {
	if job.Args.TaskID <= 0 || !job.Args.Location.Valid() {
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

func (w *TaskWorker) runExport(ctx context.Context, id int64, final bool) error {
	err := finishRemovedTask(w.Exports.Run(ctx, id), func() error {
		_, err := w.Exports.Get(ctx, id)
		return err
	})
	if errors.Is(err, delivery.ErrExportYield) {
		return river.JobSnooze(5 * time.Second)
	}
	if err != nil && final {
		receipt, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if settleErr := w.Exports.SettleFailure(receipt, id); settleErr != nil {
			slog.WarnContext(ctx, "export failure settlement deferred", "task_id", id)
			return river.JobSnooze(time.Minute)
		}
	}
	return err
}
