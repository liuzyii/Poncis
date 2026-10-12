package postgres

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync"
	"time"

	"poncis/backend/internal/biz"

	entsql "entgo.io/ent/dialect/sql"
	"github.com/jackc/pgx/v5/pgxpool"

	"poncis/backend/internal/data/ent/outbox"
)

// Event is one project-scoped invalidation delivered to connected clients.
type Event = biz.Event

// Bus fans one database notification out to the subscribers of a project.
type Bus struct {
	mu            sync.Mutex
	subscriptions map[chan Event]int64
}

func NewBus() *Bus { return &Bus{subscriptions: map[chan Event]int64{}} }
func (b *Bus) Subscribe(projectID int64) (<-chan Event, func()) {
	ch := make(chan Event, 32)
	b.mu.Lock()
	b.subscriptions[ch] = projectID
	b.mu.Unlock()
	return ch, func() { b.mu.Lock(); delete(b.subscriptions, ch); b.mu.Unlock() }
}
func (b *Bus) publish(event Event) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for ch, project := range b.subscriptions {
		if project == event.ProjectID {
			select {
			case ch <- event:
			default: // One buffered invalidation is sufficient: the client reloads current state.
			}
		}
	}
}

// Run listens across server replicas. After reconnect, a wildcard invalidation asks clients to refresh.
func (b *Bus) Run(ctx context.Context, pool *pgxpool.Pool) error {
	for ctx.Err() == nil {
		conn, err := pool.Acquire(ctx)
		if err != nil {
			if !waitEventRetry(ctx) {
				return ctx.Err()
			}
			continue
		}
		_, err = conn.Exec(ctx, `LISTEN poncis_events`)
		if err == nil {
			b.mu.Lock()
			for ch, project := range b.subscriptions {
				select {
				case ch <- Event{ProjectID: project, Kind: "refresh"}:
				default:
				}
			}
			b.mu.Unlock()
			for ctx.Err() == nil {
				notification, e := conn.Conn().WaitForNotification(ctx)
				if e != nil {
					err = e
					break
				}
				var event Event
				if e = json.Unmarshal([]byte(notification.Payload), &event); e == nil {
					b.publish(event)
				}
			}
		}
		// Discard the dedicated LISTEN connection rather than returning its subscription to the pool.
		hijacked := conn.Hijack()
		closeCtx, closeCancel := context.WithTimeout(context.Background(), 3*time.Second)
		_ = hijacked.Close(closeCtx)
		closeCancel()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		slog.Warn("notification connection lost", "error", err)
		if !waitEventRetry(ctx) {
			return ctx.Err()
		}
	}
	return ctx.Err()
}
func waitEventRetry(ctx context.Context) bool {
	timer := time.NewTimer(time.Second)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

// DispatchEvents publishes the pending outbox rows and stamps them as dispatched.
func DispatchEvents(ctx context.Context, pool *pgxpool.Pool) error {
	return InTx(ctx, pool, func(tx Tx) error {
		pending, err := ORM(tx).Outbox.Query().
			Where(outbox.DispatchedAtIsNil()).
			Order(outbox.ByID(entsql.OrderAsc())).
			Limit(100).
			ForUpdate(entsql.WithLockAction(entsql.SkipLocked)).
			All(ctx)
		if err != nil {
			return err
		}
		if len(pending) == 0 {
			return nil
		}
		ids := make([]int64, 0, len(pending))
		for _, row := range pending {
			raw, e := json.Marshal(Event{ProjectID: row.ProjectID, ObjectID: row.ObjectID, Kind: row.Kind})
			if e != nil {
				return e
			}
			// Notifying listeners is the PostgreSQL protocol and stays on the driver.
			if _, e = tx.Exec(ctx, `SELECT pg_notify('poncis_events',$1)`, string(raw)); e != nil {
				return e
			}
			ids = append(ids, row.ID)
		}
		// One generated update stamps the batch with the database clock.
		_, err = ORM(tx).Outbox.Update().
			Where(outbox.IDIn(ids...), outbox.DispatchedAtIsNil()).
			Modify(func(u *entsql.UpdateBuilder) { u.Set(outbox.FieldDispatchedAt, entsql.Expr("now()")) }).
			Save(ctx)
		return err
	})
}

// EventDispatcher publishes pending events on a short interval until the context ends.
func EventDispatcher(ctx context.Context, pool *pgxpool.Pool) {
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := DispatchEvents(ctx, pool); err != nil && ctx.Err() == nil {
				slog.Warn("notification dispatch failed", "error", err)
			}
		}
	}
}
