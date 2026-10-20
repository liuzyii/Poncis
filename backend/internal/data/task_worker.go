package data

import (
	"context"
	"errors"
	"time"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"poncis/backend/internal/biz/tasks"
	"poncis/backend/internal/data/postgres"
)

// TaskArgs queues one page or export execution. Terminology queues its owning
// group separately because a group can continue after its first task is gone.
type TaskArgs struct {
	TaskID int64 `json:"task_id,string"`
}

func (TaskArgs) Kind() string                 { return "task" }
func (TaskArgs) InsertOpts() river.InsertOpts { return river.InsertOpts{Queue: PrefillQueue} }

// TaskWorker dispatches one generic task to its registered terminal. It owns no
// workflow fields and never creates a second task from a redelivery.
type TaskWorker struct {
	river.WorkerDefaults[TaskArgs]
	DB       postgres.DBTX
	Prefill  *PrefillWorker
	Analysis *AnalysisWorker
	Export   *ExportWorker
}

func (*TaskWorker) Timeout(*river.Job[TaskArgs]) time.Duration { return batchPageBudget }

func (w *TaskWorker) Work(ctx context.Context, job *river.Job[TaskArgs]) error {
	if w.DB == nil || job.Args.TaskID <= 0 {
		return river.JobCancel(errors.New("invalid task job"))
	}
	store := newWorkStore(w.DB)
	task, err := store.task(ctx, job.Args.TaskID)
	if err != nil {
		if postgres.NoRows(err) {
			return nil
		}
		return err
	}
	if task.Status != tasks.StatusQueued && task.Status != tasks.StatusRunning {
		return nil
	}
	if task.RunID <= 0 {
		return postgres.ErrInvalid("Task has no work run")
	}
	run, err := store.run(ctx, task.RunID)
	if err != nil {
		return err
	}
	switch run.Kind {
	case tasks.KindPrefill:
		if w.Prefill == nil {
			return river.JobCancel(errors.New("prefill terminal is not configured"))
		}
		return w.Prefill.Work(ctx, &river.Job[PrefillArgs]{JobRow: &rivertype.JobRow{
			Attempt: job.Attempt, MaxAttempts: job.MaxAttempts}, Args: PrefillArgs{TaskID: task.ID}})
	case tasks.KindAnalysis:
		if w.Analysis == nil {
			return river.JobCancel(errors.New("analysis terminal is not configured"))
		}
		return w.Analysis.Work(ctx, &river.Job[AnalysisArgs]{JobRow: &rivertype.JobRow{
			Attempt: job.Attempt, MaxAttempts: job.MaxAttempts}, Args: AnalysisArgs{TaskID: task.ID}})
	case tasks.KindExport:
		if w.Export == nil {
			return river.JobCancel(errors.New("export terminal is not configured"))
		}
		return w.Export.Work(ctx, &river.Job[ExportArgs]{JobRow: &rivertype.JobRow{
			Attempt: job.Attempt, MaxAttempts: job.MaxAttempts}, Args: ExportArgs{TaskID: task.ID}})
	default:
		return river.JobCancel(errors.New("task has no generic terminal"))
	}
}
