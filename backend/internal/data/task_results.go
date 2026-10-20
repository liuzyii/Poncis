package data

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"poncis/backend/internal/biz/automation"
	"poncis/backend/internal/biz/tasks"
	"poncis/backend/internal/data/redisstore"
)

type taskDeliveryMetadata struct {
	ID, ProjectID, ActorID int64
	Status                 string
	HasResult              bool
}
type taskResultSubscriber struct{ project, actor int64 }

// TaskResults transports disposable bodies between HTTP and the task engine.
// Only browser subscriptions are local; bodies and their expiry belong to Redis.
type TaskResults[T any] struct {
	store       *redisstore.Store
	kind        string
	ttl         time.Duration
	mu          sync.Mutex
	subscribers map[chan T]taskResultSubscriber
	metadata    func(T) taskDeliveryMetadata
	prepare     func(T) T
}

func newTaskResults[T any](store *redisstore.Store, kind string, ttl time.Duration, metadata func(T) taskDeliveryMetadata, prepare func(T) T) (*TaskResults[T], error) {
	if ttl <= 0 {
		return nil, errors.New("task result TTL must be positive")
	}
	return &TaskResults[T]{store: store, kind: kind, ttl: ttl, subscribers: make(map[chan T]taskResultSubscriber), metadata: metadata, prepare: prepare}, nil
}
func (b *TaskResults[T]) key(id, actor int64) string {
	return fmt.Sprintf("poncis:result:%s:%d:%d", b.kind, actor, id)
}
func (b *TaskResults[T]) channel() string { return "poncis:result:" + b.kind }
func (b *TaskResults[T]) BeginDelivery(ctx context.Context, value T) error {
	meta := b.metadata(value)
	if meta.ID <= 0 || meta.ActorID <= 0 || meta.Status != tasks.StatusQueued && meta.Status != tasks.StatusRunning {
		return nil
	}
	return b.store.Reserve(ctx, b.key(meta.ID, meta.ActorID), batchPageBudget+time.Minute)
}
func (b *TaskResults[T]) DiscardPending(ctx context.Context, id, actor int64) error {
	return b.store.DiscardReservation(ctx, b.key(id, actor))
}

// Store runs before the successful receipt commit. Failure rolls that transaction
// back; readers still require a succeeded PG receipt before exposing any body.
func (b *TaskResults[T]) Store(ctx context.Context, value T) error {
	meta := b.metadata(value)
	if meta.ID <= 0 || meta.ActorID <= 0 || meta.Status != tasks.StatusSucceeded || !meta.HasResult {
		return errors.New("invalid task result")
	}
	raw, err := json.Marshal(b.prepare(value))
	if err != nil {
		return err
	}
	return b.store.Set(ctx, b.key(meta.ID, meta.ActorID), raw, b.ttl)
}

// Broadcast only an identifier. A receiving server fetches the body once.
func (b *TaskResults[T]) Publish(ctx context.Context, value T) error {
	meta := b.metadata(value)
	if meta.Status != tasks.StatusSucceeded || !meta.HasResult {
		return nil
	}
	raw, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	return b.store.Publish(ctx, b.channel(), raw)
}
func (b *TaskResults[T]) AvailableMany(ctx context.Context, ids []int64, actor int64) (map[int64]bool, error) {
	keys := make([]string, len(ids))
	for i, id := range ids {
		keys[i] = b.key(id, actor)
	}
	values, err := b.store.Exists(ctx, keys)
	if err != nil {
		return nil, err
	}
	out := make(map[int64]bool, len(ids))
	for i, id := range ids {
		out[id] = values[i]
	}
	return out, nil
}
func (b *TaskResults[T]) Result(ctx context.Context, id, actor int64) (T, bool, error) {
	var value T
	raw, ok, err := b.store.Get(ctx, b.key(id, actor))
	if err != nil || !ok || len(raw) == 0 {
		return value, false, err
	}
	if err := json.Unmarshal(raw, &value); err != nil {
		return value, false, err
	}
	meta := b.metadata(value)
	if meta.ID != id || meta.ActorID != actor || meta.Status != tasks.StatusSucceeded || !meta.HasResult {
		return value, false, errors.New("invalid cached task result")
	}
	return value, true, nil
}
func (b *TaskResults[T]) Subscribe(projectID, actorID int64) (<-chan T, func()) {
	ch := make(chan T, 8)
	b.mu.Lock()
	b.subscribers[ch] = taskResultSubscriber{projectID, actorID}
	b.mu.Unlock()
	return ch, func() { b.mu.Lock(); delete(b.subscribers, ch); b.mu.Unlock() }
}
func (b *TaskResults[T]) Serve(ctx context.Context) error {
	return b.store.Listen(ctx, b.channel(), func(raw []byte) {
		var meta taskDeliveryMetadata
		if json.Unmarshal(raw, &meta) != nil {
			return
		}
		b.mu.Lock()
		needed := false
		for _, sub := range b.subscribers {
			if sub.actor == meta.ActorID && sub.project == meta.ProjectID {
				needed = true
				break
			}
		}
		b.mu.Unlock()
		if !needed {
			return
		}
		value, ok, err := b.Result(ctx, meta.ID, meta.ActorID)
		if err != nil {
			slog.WarnContext(ctx, "result notification read failed", "kind", b.kind, "task_id", meta.ID)
			return
		}
		if !ok {
			return
		}
		body, err := json.Marshal(value)
		if err != nil {
			return
		}
		b.mu.Lock()
		defer b.mu.Unlock()
		for ch, sub := range b.subscribers {
			if sub.actor != meta.ActorID || sub.project != meta.ProjectID {
				continue
			}
			var copy T
			if json.Unmarshal(body, &copy) != nil {
				continue
			}
			select {
			case ch <- copy:
			default:
			}
		}
	})
}
func NewAnalysisResults(store *redisstore.Store, ttl time.Duration) (*TaskResults[automation.AnalysisTask], error) {
	return newTaskResults(store, tasks.KindAnalysis, ttl, func(value automation.AnalysisTask) taskDeliveryMetadata {
		return taskDeliveryMetadata{ID: value.ID, ProjectID: value.ProjectID, ActorID: value.InitiatedBy, Status: value.Status, HasResult: value.Result != nil}
	}, func(value automation.AnalysisTask) automation.AnalysisTask { return value })
}
