package automation

import (
	"context"
	"errors"
	"log/slog"

	"poncis/backend/internal/biz/tasks"
)

type executionReceipt interface{ Metadata() tasks.Metadata }

type pageFailure[T executionReceipt] interface {
	Read(context.Context, int64) (T, error)
	Fail(context.Context, tasks.Metadata) (bool, error)
}

// Only the two page inference workflows share this pipeline. Their current-input
// capture, model rules and page compatibility checks remain typed operations.
type pageExecution[T executionReceipt] interface {
	pageFailure[T]
	Claim(context.Context, int64) (T, bool, error)
	Capture(context.Context, Writer, T) (T, error)
	Infer(context.Context, T) (pageAnswer, error)
	Complete(context.Context, Writer, T, ModelResult) (T, bool, error)
}

func recoverPageExecution[T executionReceipt](ctx context.Context, id int64, kind string, flow pageFailure[T]) error {
	value, err := flow.Read(ctx, id)
	if err != nil || value.Metadata().Status != tasks.StatusRunning {
		return err
	}
	return closePageExecution(ctx, value.Metadata(), kind, "worker_interrupted", flow.Fail)
}

func closePageExecution(ctx context.Context, expected tasks.Metadata, kind, reason string, fail func(context.Context, tasks.Metadata) (bool, error)) error {
	receipt, cancel := taskReceiptContext(ctx)
	defer cancel()
	changed, err := fail(receipt, expected)
	if err != nil {
		return err
	}
	if changed {
		message := kind + " execution settled"
		if reason == "worker_interrupted" {
			message = "interrupted " + kind + " closed"
		}
		slog.WarnContext(ctx, message, "task_id", expected.ID, "task_kind", kind, "reason", reason)
	}
	return nil
}

type pageAnswer struct {
	result     ModelResult
	metadata   ModelMetadata
	imageBytes int
}
type pageOutcome[T executionReceipt] struct {
	task      T
	answer    pageAnswer
	completed bool
}

type phaseFailure struct {
	phase    string
	cause    error
	metadata *ModelMetadata
}

func (e *phaseFailure) Error() string { return e.cause.Error() }
func (e *phaseFailure) Unwrap() error { return e.cause }

func executePage[T executionReceipt](ctx context.Context, repository Repository, id int64, kind string, flow pageExecution[T], results ResultWriter[T]) (pageOutcome[T], error) {
	var out pageOutcome[T]
	call, claimed, err := flow.Claim(ctx, id)
	if err != nil {
		return out, err
	}
	if !claimed {
		out.task, err = flow.Read(ctx, id)
		return out, err
	}
	fail := func(phase string, cause error) (pageOutcome[T], error) {
		var detail *phaseFailure
		if errors.As(cause, &detail) {
			phase = detail.phase
		}
		changed, failure := recordExecutionFailure(ctx, kind, call.Metadata(), phase, cause, flow.Fail)
		if !changed {
			// A replacement is another execution. Retire this delivery without
			// passing its obsolete error to queue exhaustion handling for the new task.
			receipt, cancel := taskReceiptContext(ctx)
			defer cancel()
			current, readErr := flow.Read(receipt, id)
			if readErr == nil && !current.Metadata().SameIdentity(call.Metadata()) {
				return pageOutcome[T]{task: current}, nil
			}
		}
		return pageOutcome[T]{}, failure
	}
	var captured T
	err = repository.Within(ctx, func(w Writer) error {
		captured, err = flow.Capture(ctx, w, call)
		return err
	})
	if err != nil {
		return fail("page_changed", err)
	}
	if captured.Metadata().Status != tasks.StatusRunning {
		out.task = captured
		return out, nil
	}
	answer, err := flow.Infer(ctx, captured)
	if err != nil {
		return fail("model_failed", err)
	}
	receipt, cancel := taskReceiptContext(ctx)
	defer cancel()
	err = repository.Within(receipt, func(w Writer) error {
		out.task, out.completed, err = flow.Complete(receipt, w, captured, answer.result)
		if err != nil {
			return err
		}
		if out.completed && results != nil {
			return results.Store(receipt, out.task)
		}
		return nil
	})
	if err != nil {
		return fail("completion_failed", &phaseFailure{phase: "completion_failed", cause: err, metadata: &answer.metadata})
	}
	out.answer = answer
	return out, nil
}

// Failure output is emitted only by the writer that actually closes the receipt.
// A late provider failure cannot relabel or log an already terminal task.
func recordExecutionFailure(ctx context.Context, kind string, expected tasks.Metadata, phase string, cause error, fail func(context.Context, tasks.Metadata) (bool, error)) (bool, error) {
	receipt, cancel := taskReceiptContext(ctx)
	defer cancel()
	changed, err := fail(receipt, expected)
	failed, unavailable := "analysis failed", "analysis failure could not be recorded"
	if kind == tasks.KindPrefill {
		failed, unavailable = "Prefill execution failed", "Prefill failure could not be recorded"
	}
	attributes := []any{"task_id", expected.ID, "task_kind", kind, "phase_code", phase, "error", cause}
	var inference *phaseFailure
	if errors.As(cause, &inference) && inference.metadata != nil {
		metadata := inference.metadata
		attributes = append(attributes, "model", metadata.Model, "prompt_version", metadata.PromptVersion, "request_id", metadata.RequestID, "attempts", metadata.Attempts)
	}
	var validation *ValidationError
	if errors.As(cause, &validation) {
		attributes = append(attributes, "validation_strategy", validation.Strategy, "item_key", validation.ItemKey, "source_id", validation.SourceID)
	}
	if err != nil {
		slog.ErrorContext(ctx, unavailable, append(attributes, "record_error", err)...)
		return changed, errors.Join(cause, err)
	}
	if changed {
		slog.ErrorContext(ctx, failed, attributes...)
	}
	return changed, cause
}
