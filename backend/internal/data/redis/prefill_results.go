package redis

import (
	"time"

	"poncis/backend/internal/biz/automation"
	"poncis/backend/internal/biz/tasks"
)

// PrefillResults is the typed page-prefill transport shared with the generic task buffer.
type PrefillResults = TaskResults[automation.PrefillTask]

// NewPrefillResults keeps the captured entry baselines for delivery, not the full model context.
func NewPrefillResults(store *Store, ttl time.Duration) (*PrefillResults, error) {
	return newTaskResults(store, tasks.KindPrefill, ttl, func(value automation.PrefillTask) bool { return value.Result != nil }, func(value automation.PrefillTask) automation.PrefillTask {
		value.Input.Context, value.Input.Terms = nil, nil
		return value
	})
}
