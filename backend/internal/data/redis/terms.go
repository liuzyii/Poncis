package redis

import (
	"time"

	"poncis/backend/internal/biz/automation"
	"poncis/backend/internal/biz/tasks"
)

// NewTermResults shares the ordinary task-result budget and lifetime. Formal
// terminology remains in PostgreSQL; these are unconfirmed extraction proposals.
func NewTermResults(store *Store, ttl time.Duration) (*TaskResults[automation.TermTask], error) {
	return newTaskResults(store, tasks.KindTerms, ttl, func(value automation.TermTask) bool { return value.Result != nil }, func(value automation.TermTask) automation.TermTask { return value })
}
