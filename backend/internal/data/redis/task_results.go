package redis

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
)

type taskResultValue interface{ Metadata() tasks.Metadata }

// The notification is only a wake-up identity. The expiring body stays in Redis;
// task lifecycle and permission decisions remain authoritative in PostgreSQL.
type taskResultNotice struct {
	ID, ProjectID, ActorID int64
	QueuedAt               time.Time
}
type taskResultSubscriber struct{ project, actor int64 }

// TaskResults transports disposable bodies between HTTP and the task engine.
// Only browser subscriptions are local; bodies and their expiry belong to Redis.
type TaskResults[T taskResultValue] struct {
	store       *Store
	kind        string
	ttl         time.Duration
	mu          sync.Mutex
	subscribers map[chan T]taskResultSubscriber
	hasResult   func(T) bool
	prepare     func(T) T
}

func newTaskResults[T taskResultValue](store *Store, kind string, ttl time.Duration, hasResult func(T) bool, prepare func(T) T) (*TaskResults[T], error) {
	if ttl <= 0 {
		return nil, errors.New("task result TTL must be positive")
	}
	return &TaskResults[T]{store: store, kind: kind, ttl: ttl, subscribers: make(map[chan T]taskResultSubscriber), hasResult: hasResult, prepare: prepare}, nil
}
func (b *TaskResults[T]) key(meta tasks.Metadata) string {
	return fmt.Sprintf("poncis:result:%s:%d:%d:%d:%d", b.kind, meta.InitiatedBy, meta.ProjectID, meta.ID, meta.QueuedAt.UnixMilli())
}
func (b *TaskResults[T]) channel() string { return "poncis:result:" + b.kind }
func (b *TaskResults[T]) validateIdentity(meta tasks.Metadata) error {
	if meta.Kind != b.kind || meta.ID <= 0 || meta.ProjectID <= 0 || meta.InitiatedBy <= 0 || meta.QueuedAt.IsZero() {
		return errors.New("invalid task result identity")
	}
	return nil
}
func (b *TaskResults[T]) BeginDelivery(ctx context.Context, value T, window time.Duration) error {
	meta := value.Metadata()
	if err := b.validateIdentity(meta); err != nil {
		return err
	}
	if window <= 0 {
		return errors.New("task delivery window must be positive")
	}
	if meta.Status != tasks.StatusQueued && meta.Status != tasks.StatusRunning {
		return nil
	}
	return b.store.Reserve(ctx, b.key(meta), window)
}
func (b *TaskResults[T]) DiscardPending(ctx context.Context, meta tasks.Metadata) error {
	if err := b.validateIdentity(meta); err != nil {
		return err
	}
	return b.store.DiscardReservation(ctx, b.key(meta))
}

// Store precedes the successful receipt commit. Readers require that committed
// receipt's complete identity, so rollback or an older database cannot supply it.
func (b *TaskResults[T]) Store(ctx context.Context, value T) error {
	meta := value.Metadata()
	if err := b.validateIdentity(meta); err != nil {
		return err
	}
	if meta.Status != tasks.StatusSucceeded || !b.hasResult(value) {
		return errors.New("invalid task result")
	}
	raw, err := json.Marshal(b.prepare(value))
	if err != nil {
		return err
	}
	return b.store.Set(ctx, b.key(meta), raw, b.ttl)
}

func (b *TaskResults[T]) Publish(ctx context.Context, value T) error {
	meta := value.Metadata()
	if meta.Status != tasks.StatusSucceeded || !b.hasResult(value) {
		return nil
	}
	if err := b.validateIdentity(meta); err != nil {
		return err
	}
	raw, err := json.Marshal(taskResultNotice{ID: meta.ID, ProjectID: meta.ProjectID, ActorID: meta.InitiatedBy, QueuedAt: meta.QueuedAt})
	if err != nil {
		return err
	}
	return b.store.Publish(ctx, b.channel(), raw)
}
func (b *TaskResults[T]) AvailableMany(ctx context.Context, identities []tasks.Metadata) (map[int64]bool, error) {
	keys := make([]string, len(identities))
	for i, meta := range identities {
		if err := b.validateIdentity(meta); err != nil {
			return nil, err
		}
		keys[i] = b.key(meta)
	}
	values, err := b.store.Exists(ctx, keys)
	if err != nil {
		return nil, err
	}
	out := make(map[int64]bool, len(identities))
	for i, meta := range identities {
		out[meta.ID] = values[i]
	}
	return out, nil
}
func (b *TaskResults[T]) Result(ctx context.Context, expected tasks.Metadata) (T, bool, error) {
	var value T
	if err := b.validateIdentity(expected); err != nil {
		return value, false, err
	}
	raw, ok, err := b.store.Get(ctx, b.key(expected))
	if err != nil || !ok || len(raw) == 0 {
		return value, false, err
	}
	if err := json.Unmarshal(raw, &value); err != nil {
		return value, false, err
	}
	meta := value.Metadata()
	if !meta.SameIdentity(expected) || meta.Status != tasks.StatusSucceeded || !b.hasResult(value) {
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
		var notice taskResultNotice
		if json.Unmarshal(raw, &notice) != nil {
			return
		}
		meta := tasks.Metadata{Kind: b.kind, ID: notice.ID, ProjectID: notice.ProjectID, InitiatedBy: notice.ActorID, QueuedAt: notice.QueuedAt}
		if b.validateIdentity(meta) != nil {
			return
		}
		b.mu.Lock()
		needed := false
		for _, sub := range b.subscribers {
			if sub.actor == meta.InitiatedBy && sub.project == meta.ProjectID {
				needed = true
				break
			}
		}
		b.mu.Unlock()
		if !needed {
			return
		}
		value, ok, err := b.Result(ctx, meta)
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
			if sub.actor != meta.InitiatedBy || sub.project != meta.ProjectID {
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
func NewAnalysisResults(store *Store, ttl time.Duration) (*TaskResults[automation.AnalysisTask], error) {
	return newTaskResults(store, tasks.KindAnalysis, ttl, func(value automation.AnalysisTask) bool { return value.Result != nil }, func(value automation.AnalysisTask) automation.AnalysisTask { return value })
}
