package automation

import (
	"context"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/automation"
	"poncis/backend/internal/biz/tasks"
)

func termResultError(err error) error {
	return &biz.Error{Code: biz.CodeUnavailable, Message: "Temporary terminology results are unavailable", Cause: err}
}

func (r *TermTaskRepository) attachResult(ctx context.Context, value automation.TermTask) (automation.TermTask, error) {
	if value.Status != tasks.StatusSucceeded {
		return value, nil
	}
	cached, ok, err := r.results.Result(ctx, value.Metadata())
	if err != nil {
		return value, termResultError(err)
	}
	if ok {
		// The database owns identity, state and timestamps. Cached metadata is only
		// an envelope for its private body and never replaces the current receipt.
		value.Result = cached.Result
	}
	return value, nil
}
