package queue

import (
	"context"
	"errors"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/riverqueue/river"

	"poncis/backend/internal/biz/automation"
	"poncis/backend/internal/biz/delivery"
	"poncis/backend/internal/biz/tasks"
	"poncis/backend/internal/data/postgres"
	enttask "poncis/backend/internal/data/postgres/ent/task"
	entworkrun "poncis/backend/internal/data/postgres/ent/workrun"
	redisdata "poncis/backend/internal/data/redis"
)

// TaskWorker is the queue entry for page automation and exports. It owns no
// workflow fields and never creates a second task from a redelivery.
type TaskWorker struct {
	river.WorkerDefaults[TaskArgs]
	DB              postgres.DBTX
	Automation      *automation.Service
	Exports         *delivery.ExportService
	PrefillResults  *redisdata.PrefillResults
	AnalysisResults *redisdata.TaskResults[automation.AnalysisTask]
}

func (*TaskWorker) Timeout(*river.Job[TaskArgs]) time.Duration { return pageTimeout }

func (w *TaskWorker) Work(ctx context.Context, job *river.Job[TaskArgs]) error {
	if w.DB == nil || job.Args.TaskID <= 0 {
		return river.JobCancel(errors.New("invalid task job"))
	}
	// Routing needs only the live receipt and its kind, not a repository or a
	// complete work-run projection. LEFT JOIN preserves incomplete-receipt errors.
	receipt := postgres.Table(enttask.Table, "t")
	run := postgres.Table(entworkrun.Table, "r")
	query := entsql.Dialect(dialect.Postgres).Select(receipt.C(enttask.FieldID),
		receipt.C(enttask.FieldStatus), receipt.C(enttask.FieldRunID)).From(receipt).
		LeftJoin(run).On(receipt.C(enttask.FieldRunID), run.C(entworkrun.FieldID)).
		AppendSelect(run.C(entworkrun.FieldKind)).
		Where(entsql.EQ(receipt.C(enttask.FieldID), job.Args.TaskID))
	task, err := postgres.EntOne[struct {
		ID     int64   `db:"id"`
		Status string  `db:"status"`
		RunID  *int64  `db:"run_id"`
		Kind   *string `db:"kind"`
	}](ctx, w.DB, query)
	if err != nil {
		if postgres.NoRows(err) {
			return nil
		}
		return err
	}
	if task.Status != tasks.StatusQueued && task.Status != tasks.StatusRunning {
		return nil
	}
	if task.RunID == nil || *task.RunID <= 0 || task.Kind == nil {
		return postgres.ErrInvalid("Task has no work run")
	}
	switch *task.Kind {
	case tasks.KindPrefill:
		if w.Automation == nil {
			return river.JobCancel(errors.New("prefill service is not configured"))
		}
		return w.runPrefill(ctx, task.ID, job.Attempt, job.Attempt >= job.MaxAttempts)
	case tasks.KindAnalysis:
		if w.Automation == nil {
			return river.JobCancel(errors.New("analysis service is not configured"))
		}
		return w.runAnalysis(ctx, task.ID, job.Attempt, job.Attempt >= job.MaxAttempts)
	case tasks.KindExport:
		if w.Exports == nil {
			return river.JobCancel(errors.New("export service is not configured"))
		}
		return w.runExport(ctx, task.ID, job.Attempt >= job.MaxAttempts)
	default:
		return river.JobCancel(errors.New("task kind has no queue handler"))
	}
}
