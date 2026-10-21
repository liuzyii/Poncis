package postgres

import (
	"time"
)

// Time converts a stored Unix millisecond timestamp at the persistence boundary.
func Time(ms int64) time.Time { return time.UnixMilli(ms).UTC() }

func TimePointer(ms *int64) *time.Time {
	if ms == nil {
		return nil
	}
	value := Time(*ms)
	return &value
}
