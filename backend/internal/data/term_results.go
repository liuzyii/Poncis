package data

import (
	"context"
	"time"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/automation"
	"poncis/backend/internal/biz/tasks"
	"poncis/backend/internal/data/redisstore"
)

// NewTermResults shares the ordinary task-result budget and lifetime. Formal
// terminology remains in PostgreSQL; these are unconfirmed extraction proposals.
func NewTermResults(store *redisstore.Store, ttl time.Duration) (*TaskResults[automation.TermTask], error) {
	return newTaskResults(store, tasks.KindTerms, ttl, func(value automation.TermTask) taskDeliveryMetadata {
		return taskDeliveryMetadata{ID: value.ID, ProjectID: value.ProjectID, ActorID: value.InitiatedBy,
			Status: value.Status, HasResult: value.Result != nil}
	}, func(value automation.TermTask) automation.TermTask { return value })
}

func termResultError(err error) error {
	return &biz.Error{Code: biz.CodeUnavailable, Message: "Temporary terminology results are unavailable", Cause: err}
}

func (r *TermTaskRepository) attachResult(ctx context.Context, value automation.TermTask) (automation.TermTask, error) {
	if value.Status != tasks.StatusSucceeded {
		return value, nil
	}
	cached, ok, err := r.results.Result(ctx, value.ID, value.InitiatedBy)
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
