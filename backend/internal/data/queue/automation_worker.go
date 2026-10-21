package queue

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
)

func (w *TaskWorker) runPrefill(ctx context.Context, id int64, attempt int, final bool) error {
	var err error
	if attempt > 1 {
		err = w.Automation.RecoverInterruptedPrefill(ctx, id)
	}
	if err == nil && w.PrefillResults != nil {
		var current automation.PrefillTask
		current, err = w.Automation.Get(ctx, id)
		if err == nil {
			err = w.PrefillResults.BeginDelivery(ctx, current, pageTimeout+time.Minute)
		}
	}
	if err == nil {
		var value automation.PrefillTask
		value, err = w.Automation.ExecutePrefill(ctx, id)
		if err == nil && w.PrefillResults != nil {
			if value.Status == tasks.StatusFailed || value.Status == tasks.StatusCancelled {
				_ = w.PrefillResults.DiscardPending(ctx, value.Metadata())
			} else if value.Scope != "page" {
				if publishErr := w.PrefillResults.Publish(ctx, value); publishErr != nil {
					slog.WarnContext(ctx, "result notification failed", "task_id", value.ID)
				}
			}
		}
	}
	return finishAutomationExecution(ctx, id, err, final,
		func() (string, error) {
			task, err := w.Automation.Get(ctx, id)
			if err == nil && w.PrefillResults != nil && (task.Status == tasks.StatusFailed || task.Status == tasks.StatusCancelled) {
				_ = w.PrefillResults.DiscardPending(ctx, task.Metadata())
			}
			return task.Status, err
		},
		func() error { return w.Automation.SettlePrefillFailure(ctx, id) })
}

func (w *TaskWorker) runAnalysis(ctx context.Context, id int64, attempt int, final bool) error {
	var err error
	if attempt > 1 {
		err = w.Automation.RecoverInterruptedAnalysis(ctx, id)
	}
	if err == nil && w.AnalysisResults != nil {
		// Reserve result delivery until execution and its receipt transaction finish.
		var current automation.AnalysisTask
		current, err = w.Automation.GetAnalysis(ctx, id)
		if err == nil {
			err = w.AnalysisResults.BeginDelivery(ctx, current, pageTimeout+time.Minute)
		}
	}
	if err == nil {
		// ExecuteAnalysis returns this invocation's page result for transient delivery.
		var value automation.AnalysisTask
		value, err = w.Automation.ExecuteAnalysis(ctx, id)
		if err == nil && w.AnalysisResults != nil {
			if value.Status == tasks.StatusFailed || value.Status == tasks.StatusCancelled {
				_ = w.AnalysisResults.DiscardPending(ctx, value.Metadata())
			} else if value.Scope != "page" {
				if publishErr := w.AnalysisResults.Publish(ctx, value); publishErr != nil {
					slog.WarnContext(ctx, "result notification failed", "task_id", value.ID)
				}
			}
		}
	}
	return finishAutomationExecution(ctx, id, err, final,
		func() (string, error) {
			task, err := w.Automation.GetAnalysis(ctx, id)
			if err == nil && w.AnalysisResults != nil && (task.Status == tasks.StatusFailed || task.Status == tasks.StatusCancelled) {
				_ = w.AnalysisResults.DiscardPending(ctx, task.Metadata())
			}
			return task.Status, err
		},
		func() error { return w.Automation.SettleAnalysisFailure(ctx, id) })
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
