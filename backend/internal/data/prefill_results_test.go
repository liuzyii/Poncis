package data

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"poncis/backend/internal/biz/automation"
	"poncis/backend/internal/biz/tasks"
	"poncis/backend/internal/data/redisstore"
)

func resultTestStore(t *testing.T) *redisstore.Store {
	t.Helper()
	address := os.Getenv("PONCIS_REDIS_TEST_ADDRESS")
	if address == "" {
		t.Skip("requires an isolated Redis on 127.0.0.1:56380")
	}
	if address != "127.0.0.1:56380" {
		t.Fatal("refusing non-isolated Redis address")
	}
	store := redisstore.New(address, "")
	t.Cleanup(func() { _ = store.Close() })
	if err := store.Ping(context.Background()); err != nil {
		t.Fatal(err)
	}
	return store
}
func transportPrefill(id, project, actor int64) automation.PrefillTask {
	return automation.PrefillTask{Base: tasks.Base{ID: id, ProjectID: project, InitiatedBy: actor, Status: "succeeded"},
		Input: automation.Input{PageID: 10, SourceLanguage: "ja", TargetLanguage: "zh-CN", Context: &automation.TranslationContext{},
			Terms: []automation.TermReference{{}}, Sources: []automation.SourceInput{{Current: &automation.CurrentText{Content: "baseline"}}}},
		Result: &automation.ModelResult{Items: []automation.Item{{ItemKey: "entry", Translation: "proposal"}}}}
}

func TestRedisResultsCrossClientIsolationExpiryAndReservation(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	publisher, err := NewPrefillResults(resultTestStore(t), 23*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	listener, err := NewPrefillResults(resultTestStore(t), 23*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	control := redis.NewClient(&redis.Options{Addr: "127.0.0.1:56380"})
	defer control.Close()
	actor := time.Now().UnixNano()
	value := transportPrefill(100, 20, actor)
	owner, stop := listener.Subscribe(20, actor)
	defer stop()
	peer, stopPeer := listener.Subscribe(20, actor+1)
	defer stopPeer()
	second, stopSecond := listener.Subscribe(20, actor)
	defer stopSecond()
	done := make(chan error, 1)
	go func() { done <- listener.Serve(ctx) }()
	defer func() { cancel(); <-done }()
	for {
		counts, err := control.PubSubNumSub(ctx, listener.channel()).Result()
		if err != nil {
			t.Fatal(err)
		}
		if counts[listener.channel()] > 0 {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("listener not ready")
		case <-time.After(10 * time.Millisecond):
		}
	}
	pending := value
	pending.Status, pending.Result = "queued", nil
	if err := publisher.BeginDelivery(ctx, pending); err != nil {
		t.Fatal(err)
	}
	firstTTL := control.PTTL(ctx, publisher.key(value.ID, actor)).Val()
	if _, ok, err := listener.Result(ctx, value.ID, actor); err != nil || ok {
		t.Fatal("reservation exposed a body", err)
	}
	if err := publisher.BeginDelivery(ctx, pending); err != nil {
		t.Fatal(err)
	}
	if ttl := control.PTTL(ctx, publisher.key(value.ID, actor)).Val(); ttl > firstTTL {
		t.Fatal("duplicate reservation extended TTL")
	}
	if err := publisher.Store(ctx, value); err != nil {
		t.Fatal(err)
	}
	if ttl := control.PTTL(ctx, publisher.key(value.ID, actor)).Val(); ttl <= 22*time.Second || ttl > 23*time.Second {
		t.Fatal("configured result TTL was replaced", ttl)
	}
	if err := publisher.DiscardPending(ctx, value.ID, actor); err != nil {
		t.Fatal(err)
	}
	if err := publisher.Publish(ctx, value); err != nil {
		t.Fatal(err)
	}
	value.Result.Items[0].Translation = "mutated producer"
	select {
	case first := <-owner:
		first.Result.Items[0].Translation = "mutated subscriber"
	case <-ctx.Done():
		t.Fatal("result not pushed")
	}
	select {
	case other := <-second:
		if other.Result.Items[0].Translation != "proposal" || other.Input.Context != nil || other.Input.Terms != nil {
			t.Fatal("subscriber isolation or unnecessary context", other)
		}
	case <-ctx.Done():
		t.Fatal("second subscriber not reached")
	}
	select {
	case <-peer:
		t.Fatal("private result leaked")
	default:
	}
	if _, ok, err := listener.Result(ctx, 100, actor+1); err != nil || ok {
		t.Fatal("private read leaked", err)
	}
	read, ok, err := listener.Result(ctx, 100, actor)
	if err != nil || !ok || read.Result.Items[0].Translation != "proposal" {
		t.Fatal("cross-client read or mutation isolation", read, ok, err)
	}
	available, err := listener.AvailableMany(ctx, []int64{100, 101}, actor)
	if err != nil || !available[100] || available[101] {
		t.Fatal(available, err)
	}
	if err := control.PExpire(ctx, publisher.key(100, actor), time.Millisecond).Err(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Millisecond)
	if _, ok, err := listener.Result(ctx, 100, actor); err != nil || ok {
		t.Fatal("expired body retained", err)
	}
	pending.ID = 101
	if err := publisher.BeginDelivery(ctx, pending); err != nil {
		t.Fatal(err)
	}
	if err := publisher.DiscardPending(ctx, 101, actor); err != nil {
		t.Fatal(err)
	}
	available, err = listener.AvailableMany(ctx, []int64{101}, actor)
	if err != nil || available[101] {
		t.Fatal("failure retained reservation", available, err)
	}
}
func TestRedisResultsOutageIsNotCacheMiss(t *testing.T) {
	store := redisstore.New("127.0.0.1:1", "")
	defer store.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	results, err := NewAnalysisResults(store, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok, err := results.Result(ctx, 1, 2); err == nil || ok {
		t.Fatal("outage became miss", err)
	}
}

func TestTaskResultsRejectInvalidTTL(t *testing.T) {
	for _, ttl := range []time.Duration{0, -time.Second} {
		if _, err := NewPrefillResults(nil, ttl); err == nil {
			t.Fatal("prefill accepted invalid TTL", ttl)
		}
		if _, err := NewAnalysisResults(nil, ttl); err == nil {
			t.Fatal("analysis accepted invalid TTL", ttl)
		}
	}
}

func TestRedisResultsUseSharedMemoryBudget(t *testing.T) {
	store := resultTestStore(t)
	results, err := NewPrefillResults(store, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	value := transportPrefill(100, 20, time.Now().UnixNano())
	value.Result.Items[0].Translation = strings.Repeat("x", (8<<20)+1)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := results.Store(ctx, value); err != nil {
		t.Fatal("result rejected before Redis applies its shared memory budget", err)
	}
	read, ok, err := results.Result(ctx, value.ID, value.InitiatedBy)
	if err != nil || !ok || len(read.Result.Items[0].Translation) != len(value.Result.Items[0].Translation) {
		t.Fatal("large result was truncated or unavailable", ok, err)
	}
	control := redis.NewClient(&redis.Options{Addr: "127.0.0.1:56380"})
	defer control.Close()
	if err := control.Del(ctx, results.key(value.ID, value.InitiatedBy)).Err(); err != nil {
		t.Fatal(err)
	}
}
