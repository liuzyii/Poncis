package data

import (
	"time"

	"poncis/backend/internal/biz/automation"
	"poncis/backend/internal/biz/tasks"
	"poncis/backend/internal/data/redisstore"
)

// PrefillResults is the typed page-prefill transport shared with the generic task buffer.
type PrefillResults = TaskResults[automation.PrefillTask]

// NewPrefillResults keeps the captured entry baselines for delivery, not the full model context.
func NewPrefillResults(store *redisstore.Store, ttl time.Duration) (*PrefillResults, error) {
	return newTaskResults(store, tasks.KindPrefill, ttl, func(value automation.PrefillTask) taskDeliveryMetadata {
		return taskDeliveryMetadata{ID: value.ID, ProjectID: value.ProjectID, ActorID: value.InitiatedBy,
			Status: value.Status, HasResult: value.Result != nil}
	}, func(value automation.PrefillTask) automation.PrefillTask {
		value.Input.Context, value.Input.Terms = nil, nil
		return value
	})
}
