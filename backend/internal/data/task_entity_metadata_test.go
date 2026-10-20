package data

import (
	"testing"
	"time"

	"poncis/backend/internal/biz/tasks"
)

func TestTermTaskValuePreservesSharedLifecycle(t *testing.T) {
	queued, started, finished := int64(1780000000000), int64(1780000000100), int64(1780000000300)
	value := termTaskValue(termTaskRecord{ID: 41, GroupID: 42, ProjectID: 43, InitiatedBy: 44, Status: tasks.StatusSucceeded, RetryCount: 2, StorageBytes: 1234, QueuedAt: queued, StartedAt: &started, FinishedAt: &finished, Ordinal: 3})
	if value.ID != 41 || value.GroupID != 42 || value.ProjectID != 43 || value.InitiatedBy != 44 || value.Kind != tasks.KindTerms || value.Status != tasks.StatusSucceeded || value.RetryCount != 2 || value.StorageBytes != 1234 || value.Ordinal != 3 {
		t.Fatalf("typed task lost shared metadata: %#v", value)
	}
	if !value.QueuedAt.Equal(time.UnixMilli(queued)) || value.StartedAt == nil || !value.StartedAt.Equal(time.UnixMilli(started)) || value.FinishedAt == nil || !value.FinishedAt.Equal(time.UnixMilli(finished)) {
		t.Fatal("typed task lost backend lifecycle timestamps", value.Base)
	}
	if value.Metadata() != value.Base {
		t.Fatal("entity and shared projection disagree")
	}
	value = termTaskValue(termTaskRecord{ID: 41, Status: tasks.StatusQueued, QueuedAt: queued})
	if value.StartedAt != nil || value.FinishedAt != nil {
		t.Fatal("queued task acquired invented lifecycle times")
	}
}
