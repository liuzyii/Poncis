package api

import (
	"context"
	"errors"
	"testing"
	"time"

	"poncis/backend/internal/biz/tasks"
)

func TestInlineTaskWaitReturnsActiveReceiptWithoutStoppingExecution(t *testing.T) {
	for _, state := range []string{tasks.StatusQueued, tasks.StatusRunning} {
		t.Run(state, func(t *testing.T) {
			ctx := context.Background()
			original := tasks.Base{ID: 9, Status: state, QueuedAt: time.UnixMilli(1760000000000)}
			value, err := waitTaskWithin(ctx, func(context.Context) (tasks.Base, error) {
				return original, nil
			}, func(value tasks.Base) string { return value.Status }, 10*time.Millisecond)
			if err != nil || value != original || ctx.Err() != nil {
				t.Fatal("HTTP wait changed the task, its identity or parent execution context", value, err)
			}
		})
	}
}

func TestInlineTaskWaitReturnsTerminalReceiptImmediately(t *testing.T) {
	for _, state := range []string{tasks.StatusSucceeded, tasks.StatusFailed, tasks.StatusCancelled} {
		calls := 0
		value, err := waitTaskWithin(context.Background(), func(context.Context) (string, error) {
			calls++
			return state, nil
		}, func(value string) string { return value }, time.Second)
		if err != nil || value != state || calls != 1 {
			t.Fatal("terminal task was polled or changed", value, calls, err)
		}
	}
}

func TestInlineTaskWaitPreservesReadFailureAndClientCancellation(t *testing.T) {
	cause := errors.New("receipt read failed")
	if _, err := waitTaskWithin(context.Background(), func(context.Context) (string, error) {
		return "", cause
	}, func(value string) string { return value }, time.Second); !errors.Is(err, cause) {
		t.Fatal("receipt failure became a running task", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := waitTaskWithin(ctx, func(context.Context) (string, error) {
		return tasks.StatusRunning, nil
	}, func(value string) string { return value }, time.Second); !errors.Is(err, context.Canceled) {
		t.Fatal("client cancellation became a successful receipt", err)
	}
}
