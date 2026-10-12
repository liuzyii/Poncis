package data

import (
	"context"
	"fmt"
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
	return w.Service.Cleanup(ctx, job.Args.TaskID, job.Args.Location)
}

func (ExportArgs) Kind() string { return "export" }

type ExportWorker struct {
	river.WorkerDefaults[ExportArgs]
	Service *delivery.ExportService
}

func (w *ExportWorker) Work(ctx context.Context, job *river.Job[ExportArgs]) error {
	return finishRemovedTask(w.Service.Run(ctx, job.Args.TaskID), func() error {
		_, err := w.Service.Get(ctx, job.Args.TaskID)
		return err
	})
}
