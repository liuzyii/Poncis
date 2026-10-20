package data

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"time"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/automation"
	"poncis/backend/internal/biz/tasks"

	"github.com/riverqueue/river"
)

type PrefillArgs struct {
	TaskID int64 `json:"task_id,string"`
}

// All task kinds share the engine concurrency budget.
const PrefillQueue = river.QueueDefault

func (PrefillArgs) InsertOpts() river.InsertOpts { return river.InsertOpts{Queue: PrefillQueue} }

func (PrefillArgs) Kind() string { return tasks.KindPrefill }

type PrefillWorker struct {
	river.WorkerDefaults[PrefillArgs]
	Service *automation.Service
	Results *PrefillResults
}

func (*PrefillWorker) Timeout(*river.Job[PrefillArgs]) time.Duration { return batchPageBudget }
func (w *PrefillWorker) Work(ctx context.Context, job *river.Job[PrefillArgs]) error {
	var err error
	if job.Attempt > 1 {
		err = w.Service.RecoverInterruptedPrefill(ctx, job.Args.TaskID)
	}
	if err == nil && w.Results != nil {
		var current automation.PrefillTask
		current, err = w.Service.Get(ctx, job.Args.TaskID)
		if err == nil {
			err = w.Results.BeginDelivery(ctx, current)
		}
	}
	if err == nil {
		var value automation.PrefillTask
		value, err = w.Service.ExecutePrefill(ctx, job.Args.TaskID)
		if err == nil && w.Results != nil {
			if value.Status == tasks.StatusFailed || value.Status == tasks.StatusCancelled {
				_ = w.Results.DiscardPending(ctx, value.ID, value.InitiatedBy)
			} else if value.Scope != "page" {
				if publishErr := w.Results.Publish(ctx, value); publishErr != nil {
					slog.WarnContext(ctx, "result notification failed", "task_id", value.ID)
				}
			}
		}
	}
	return finishAutomationExecution(ctx, job.Args.TaskID, err, job.Attempt >= job.MaxAttempts,
		func() (string, error) {
			task, err := w.Service.Get(ctx, job.Args.TaskID)
			if err == nil && w.Results != nil && (task.Status == tasks.StatusFailed || task.Status == tasks.StatusCancelled) {
				_ = w.Results.DiscardPending(ctx, task.ID, task.InitiatedBy)
			}
			return task.Status, err
		},
		func() error { return w.Service.SettlePrefillFailure(ctx, job.Args.TaskID) })
}

type AnalysisArgs struct {
	TaskID int64 `json:"task_id,string"`
}

func (AnalysisArgs) Kind() string { return tasks.KindAnalysis }

// Analysis shares the one page-automation queue with prefill, including its concurrency budget.
func (AnalysisArgs) InsertOpts() river.InsertOpts { return river.InsertOpts{Queue: PrefillQueue} }

type AnalysisWorker struct {
	river.WorkerDefaults[AnalysisArgs]
	Service *automation.Service
	// Results shares disposable bodies with the HTTP service through Redis.
	Results *TaskResults[automation.AnalysisTask]
}

// A page may spend up to three minutes reading the image and three minutes in inference.
// Leave time for the short result transaction instead of inheriting River's five-minute limit.
func (*AnalysisWorker) Timeout(*river.Job[AnalysisArgs]) time.Duration { return batchPageBudget }

func (w *AnalysisWorker) Work(ctx context.Context, job *river.Job[AnalysisArgs]) error {
	var err error
	if job.Attempt > 1 {
		err = w.Service.RecoverInterruptedAnalysis(ctx, job.Args.TaskID)
	}
	if err == nil && w.Results != nil {
		// Reserve the short window between a committed success and its in-memory publication.
		var current automation.AnalysisTask
		current, err = w.Service.GetAnalysis(ctx, job.Args.TaskID)
		if err == nil {
			err = w.Results.BeginDelivery(ctx, current)
		}
	}
	if err == nil {
		// ExecuteAnalysis returns the page result from this invocation for in-memory delivery.
		var value automation.AnalysisTask
		value, err = w.Service.ExecuteAnalysis(ctx, job.Args.TaskID)
		if err == nil && w.Results != nil {
			if value.Status == tasks.StatusFailed || value.Status == tasks.StatusCancelled {
				_ = w.Results.DiscardPending(ctx, value.ID, value.InitiatedBy)
			} else if value.Scope != "page" {
				if publishErr := w.Results.Publish(ctx, value); publishErr != nil {
					slog.WarnContext(ctx, "result notification failed", "task_id", value.ID)
				}
			}
		}
	}
	return finishAutomationExecution(ctx, job.Args.TaskID, err, job.Attempt >= job.MaxAttempts,
		func() (string, error) {
			task, err := w.Service.GetAnalysis(ctx, job.Args.TaskID)
			if err == nil && w.Results != nil && (task.Status == tasks.StatusFailed || task.Status == tasks.StatusCancelled) {
				_ = w.Results.DiscardPending(ctx, task.ID, task.InitiatedBy)
			}
			return task.Status, err
		},
		func() error { return w.Service.SettleAnalysisFailure(ctx, job.Args.TaskID) })
}

// A recorded model failure is a finished queue delivery. Only unfinished infrastructure errors
// may be delivered again; exhaustion also closes their business receipt.
func finishAutomationExecution(ctx context.Context, id int64, cause error, final bool, read func() (string, error), settle func() error) error {
	if cause == nil {
		return nil
	}
	status, err := read()
	var failure *biz.Error
	if errors.As(err, &failure) && failure.Code == biz.CodeNotFound {
		return nil
	}
	if err == nil && (status == tasks.StatusFailed || status == tasks.StatusCancelled || status == tasks.StatusSucceeded) {
		// The business failure path already logged a real failure once; a cancelled or succeeded
		// receipt is not a failure at all. Never log the same terminal failure again here.
		return nil
	}
	// The receipt is still open, or its status could not be read: the business failure path did
	// not record this execution, so keep the infrastructure diagnosis.
	label, diagnosis := status, cause
	if err != nil {
		label, diagnosis = "unknown", errors.Join(cause, err)
	}
	if final {
		if settleErr := settle(); settleErr != nil {
			logBatchFailure(ctx, id, label, errors.Join(diagnosis, settleErr))
			return errors.Join(cause, settleErr)
		}
	}
	logBatchFailure(ctx, id, label, diagnosis)
	return cause
}

// Image reads and inference each have finite provider deadlines; allow the result transaction too.
const batchPageBudget = 7 * time.Minute

// Keep useful failure diagnostics without provider messages, signed URLs or user content.
func logBatchFailure(ctx context.Context, id int64, status string, err error) {
	category := "other"
	var failure *biz.Error
	var network net.Error
	attributes := []any{"task_id", id, "status", status, "error_type", fmt.Sprintf("%T", err)}
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		category = "timeout"
	case errors.Is(err, context.Canceled):
		category = tasks.StatusCancelled
	case errors.As(err, &failure):
		category = "business"
		attributes = append(attributes, "code", string(failure.Code))
	case errors.As(err, &network):
		category = "transport"
		if network.Timeout() {
			category = "timeout"
		}
	}
	attributes = append(attributes, "error_class", category)
	slog.WarnContext(ctx, "Automation page execution failed", attributes...)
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
