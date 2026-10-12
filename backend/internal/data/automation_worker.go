package data

import (
	"context"
	"errors"
	"time"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/automation"

	"github.com/riverqueue/river"
)

type PrefillArgs struct {
	TaskID int64 `json:"task_id,string"`
}

func (PrefillArgs) Kind() string { return "prefill" }

type PrefillWorker struct {
	river.WorkerDefaults[PrefillArgs]
	Service *automation.Service
}

func (w *PrefillWorker) Work(ctx context.Context, job *river.Job[PrefillArgs]) error {
	return finishRemovedTask(w.Service.Run(ctx, job.Args.TaskID), func() error {
		_, err := w.Service.Get(ctx, job.Args.TaskID)
		return err
	})
}

type AnalysisArgs struct {
	TaskID int64 `json:"task_id,string"`
}

func (AnalysisArgs) Kind() string { return "analysis" }

type AnalysisWorker struct {
	river.WorkerDefaults[AnalysisArgs]
	Service *automation.Service
}

func (w *AnalysisWorker) Work(ctx context.Context, job *river.Job[AnalysisArgs]) error {
	return finishRemovedTask(w.Service.RunAnalysis(ctx, job.Args.TaskID), func() error {
		_, err := w.Service.GetAnalysis(ctx, job.Args.TaskID)
		return err
	})
}

type AnalysisBatchArgs struct {
	TaskIDs []int64 `json:"task_ids"`
}

func (AnalysisBatchArgs) Kind() string { return "analysis_batch" }

type AnalysisBatchWorker struct {
	river.WorkerDefaults[AnalysisBatchArgs]
	Service *automation.Service
}

// A finite slice lets River recover a crashed process. The batch yields between pages and
// resumes its persisted receipts, so this does not impose a whole-chapter duration limit.
const (
	batchTimeout = 10 * time.Minute
	// OSS can attempt three 60s reads; the model has a 3min deadline. Leave room to commit.
	batchPageBudget = 7 * time.Minute
)

func (*AnalysisBatchWorker) Timeout(*river.Job[AnalysisBatchArgs]) time.Duration { return batchTimeout }

func (w *AnalysisBatchWorker) Work(ctx context.Context, job *river.Job[AnalysisBatchArgs]) error {
	return runTaskBatch(ctx, job.Args.TaskIDs, func(ctx context.Context, id int64) (string, error) {
		call, err := w.Service.GetAnalysis(ctx, id)
		return call.Status, err
	}, w.Service.RunAnalysis)
}

type PrefillBatchArgs struct {
	TaskIDs []int64 `json:"task_ids"`
}

func (PrefillBatchArgs) Kind() string { return "prefill_batch" }

type PrefillBatchWorker struct {
	river.WorkerDefaults[PrefillBatchArgs]
	Service *automation.Service
}

func (*PrefillBatchWorker) Timeout(*river.Job[PrefillBatchArgs]) time.Duration { return batchTimeout }

func (w *PrefillBatchWorker) Work(ctx context.Context, job *river.Job[PrefillBatchArgs]) error {
	return runTaskBatch(ctx, job.Args.TaskIDs, func(ctx context.Context, id int64) (string, error) {
		call, err := w.Service.Get(ctx, id)
		return call.Status, err
	}, w.Service.Run)
}

// Each persisted receipt is read before its turn. Terminal calls never run again when a batch
// resumes; ordinary paid failures do not block the next page. Unrecorded infrastructure failures
// return to River so unfinished calls can resume, while cancellation stops immediately.
func runTaskBatch(ctx context.Context, ids []int64, status func(context.Context, int64) (string, error), run func(context.Context, int64) error) error {
	terminal := func(value string) bool {
		return value == "awaiting_save" || value == "succeeded" || value == "failed" || value == "cancelled"
	}
	missing := func(err error) bool {
		var failure *biz.Error
		return errors.As(err, &failure) && failure.Code == biz.CodeNotFound
	}
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return err
		}
		value, err := status(ctx, id)
		if missing(err) {
			continue
		}
		if err != nil {
			return err
		}
		if terminal(value) {
			continue
		}
		// Do not start another paid page close to this job's deadline. Snoozing keeps the
		// same durable batch and does not consume a recovery attempt.
		if deadline, bounded := ctx.Deadline(); bounded && time.Until(deadline) < batchPageBudget {
			return river.JobSnooze(0)
		}
		err = run(ctx, id)
		if cancelled := ctx.Err(); cancelled != nil {
			return cancelled
		}
		if err != nil {
			value, readErr := status(ctx, id)
			if missing(readErr) {
				continue
			}
			if readErr != nil {
				return readErr
			}
			if !terminal(value) {
				return err
			}
		}
	}
	return nil
}

// A deleted page can remove a task while its worker is outside a transaction. That job is done;
// other missing resources still report their error while the task itself remains present.
func finishRemovedTask(err error, read func() error) error {
	var failure *biz.Error
	if errors.As(err, &failure) && failure.Code == biz.CodeNotFound &&
		errors.As(read(), &failure) && failure.Code == biz.CodeNotFound {
		return nil
	}
	return err
}
