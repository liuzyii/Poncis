package data_test

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"

	"poncis/backend/internal/biz/automation"
	"poncis/backend/internal/biz/tasks"
	"poncis/backend/internal/data/postgres"
	automationdata "poncis/backend/internal/data/postgres/automation"
)

type taskClockReceipt struct {
	Status       string
	QueuedAt     time.Time
	StartedAt    *time.Time
	FinishedAt   *time.Time
	StorageBytes int64
}

// Shared by the existing isolated lifecycle scenarios, rather than repeating
// the same timestamp matrix for each concrete task implementation. Lifecycle
// timestamps live only on the shared execution table, keyed by task identity.
func requireTaskClock(t *testing.T, ctx context.Context, db postgres.DBTX, kind string, id int64) taskClockReceipt {
	t.Helper()
	switch kind {
	case "analysis", "prefill", "export", "terms":
	default:
		t.Fatal("not a concrete task kind", kind)
	}
	var state string
	var clock taskClockReceipt
	var queuedAt int64
	var startedAt, finishedAt *int64
	if err := db.QueryRow(ctx, `SELECT status,queued_at,started_at,finished_at,storage_bytes FROM app.task t JOIN app.work_run r ON r.id=t.run_id WHERE t.id=$1 AND r.kind=$2`, id, kind).
		Scan(&state, &queuedAt, &startedAt, &finishedAt, &clock.StorageBytes); err != nil {
		t.Fatal(err)
	}
	clock.Status = state
	clock.QueuedAt = postgres.Time(queuedAt)
	clock.StartedAt = postgres.TimePointer(startedAt)
	clock.FinishedAt = postgres.TimePointer(finishedAt)
	if clock.QueuedAt.IsZero() {
		t.Fatal("task has no database admission time", kind, id)
	}
	switch state {
	case "queued":
		if clock.StartedAt != nil || clock.FinishedAt != nil {
			t.Fatal("queued task inherited execution times", kind, id, clock)
		}
	case "running":
		if clock.StartedAt == nil || clock.FinishedAt != nil {
			t.Fatal("running task has no start or already has an end", kind, id, clock)
		}
	case "succeeded", "failed", "cancelled":
		// Skipped work, pre-execution failures and a batch's cancelled queued
		// remainder have no actual start, but every terminal receipt has an end.
		if clock.FinishedAt == nil {
			t.Fatal("terminal task has no finish time", kind, id, clock)
		}
	default:
		t.Fatal("unknown task status", state)
	}
	if clock.StartedAt != nil && (clock.StartedAt.IsZero() || clock.StartedAt.Before(clock.QueuedAt)) {
		t.Fatal("task start predates admission", kind, id, clock)
	}
	if clock.FinishedAt != nil && (clock.FinishedAt.IsZero() || clock.FinishedAt.Before(clock.QueuedAt) ||
		(clock.StartedAt != nil && clock.FinishedAt.Before(*clock.StartedAt))) {
		t.Fatal("task end predates admission or start", kind, id, clock)
	}
	return clock
}

// verifyTaskLifecycleClock exercises the shared execution receipt through the inline analysis
// workflow: admission, one winning claim, a redelivery that must not restart it, the one terminal
// finish, a late finish that must not rewrite it, and a retry that is a complete new lifecycle.
// No model call or object storage write happens here; only the receipt's own transactions run.
func verifyTaskLifecycleClock(t *testing.T, ctx context.Context, pool *pgxpool.Pool, actorID, projectID int64) {
	t.Helper()
	pageID := fixtureID()
	if _, err := pool.Exec(ctx, `INSERT INTO app.page(id,project_id,name,display_name,kind) VALUES($1,$2,'clock.png','clock','image')`, pageID, projectID); err != nil {
		t.Fatal(err)
	}
	queue, err := river.NewClient(riverpgxv5.New(pool), &river.Config{Schema: "app"})
	if err != nil {
		t.Fatal(err)
	}
	repository, err := automationdata.NewAutomationRepository(pool, queue)
	if err != nil {
		t.Fatal(err)
	}
	var created automation.AnalysisTask
	if err := repository.Within(ctx, func(w automation.Writer) error {
		var err error
		created, err = w.CreateAnalysis(ctx, projectID, pageID, actorID, 0)
		if err != nil {
			return err
		}
		_, err = w.RecordWorkRun(ctx, tasks.Record{Kind: tasks.KindAnalysis, Scope: "page", Mode: "text",
			ProjectID: projectID, PageID: pageID, ActorID: actorID, Targets: []tasks.Target{{TaskID: created.ID, ProjectID: projectID, PageID: pageID}}})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	queued := requireTaskClock(t, ctx, pool, "analysis", created.ID)
	if queued.Status != "queued" || created.Status != "queued" || created.RetryCount != 0 || created.StorageBytes != 0 {
		t.Fatal("new analysis receipt is not a clean queued lifecycle", created, queued)
	}
	claimed, ok, err := repository.ClaimAnalysis(ctx, created.ID)
	if err != nil || !ok || claimed.Status != "running" || claimed.StartedAt == nil || claimed.FinishedAt != nil {
		t.Fatal("first claim did not start exactly one execution", claimed, ok, err)
	}
	running := requireTaskClock(t, ctx, pool, "analysis", created.ID)
	if running.Status != "running" || running.StartedAt == nil || !running.StartedAt.Equal(*claimed.StartedAt) {
		t.Fatal("claimed receipt did not preserve the database start", claimed, running)
	}
	if _, ok, err = repository.ClaimAnalysis(ctx, created.ID); err != nil || ok {
		t.Fatal("redelivered claim restarted a running receipt", ok, err)
	}
	redelivered := requireTaskClock(t, ctx, pool, "analysis", created.ID)
	if redelivered.Status != "running" || !redelivered.StartedAt.Equal(*running.StartedAt) {
		t.Fatal("rejected claim rewrote the running lifecycle", redelivered)
	}
	if err := repository.Within(ctx, func(w automation.Writer) error {
		_, err := w.CompleteAnalysis(ctx, claimed)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	finished := requireTaskClock(t, ctx, pool, "analysis", created.ID)
	if finished.Status != "succeeded" || finished.StartedAt == nil || finished.FinishedAt == nil || !finished.StartedAt.Equal(*running.StartedAt) {
		t.Fatal("finish did not close the same lifecycle", finished)
	}
	lateChanged, err := repository.FailAnalysis(ctx, created.ID)
	if err != nil || lateChanged {
		t.Fatal("late failure rewrote a terminal receipt", lateChanged, err)
	}
	late := requireTaskClock(t, ctx, pool, "analysis", created.ID)
	if late.Status != "succeeded" || late.StartedAt == nil || late.FinishedAt == nil ||
		!late.StartedAt.Equal(*finished.StartedAt) || !late.FinishedAt.Equal(*finished.FinishedAt) || late.StorageBytes != finished.StorageBytes {
		t.Fatal("late finish changed terminal status, clock or storage", finished, late)
	}
	current, err := repository.Analysis(ctx, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	var retried automation.AnalysisTask
	if err := repository.Within(ctx, func(w automation.Writer) error {
		var err error
		retried, err = w.ChangeAnalysis(ctx, current, true)
		if err != nil {
			return err
		}
		_, err = w.RecordWorkRun(ctx, tasks.Record{Kind: tasks.KindAnalysis, Scope: "page", Mode: "text",
			ProjectID: projectID, PageID: pageID, ActorID: actorID, RetryCount: retried.RetryCount, Targets: []tasks.Target{{TaskID: retried.ID, ProjectID: projectID, PageID: pageID}}})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if retried.ID == created.ID || retried.RetryCount != 1 || retried.Status != "queued" || retried.StartedAt != nil || retried.FinishedAt != nil || retried.StorageBytes != 0 {
		t.Fatal("retry reused the original receipt or inherited its lifecycle", retried)
	}
	retriedQueued := requireTaskClock(t, ctx, pool, "analysis", retried.ID)
	if retriedQueued.Status != "queued" || retriedQueued.StartedAt != nil || retriedQueued.FinishedAt != nil {
		t.Fatal("retry is not a fresh queued lifecycle", retriedQueued)
	}
	retriedClaimed, ok, err := repository.ClaimAnalysis(ctx, retried.ID)
	if err != nil || !ok || retriedClaimed.Status != "running" || retriedClaimed.StartedAt == nil || retriedClaimed.RetryCount != 1 {
		t.Fatal("retry did not start its own execution", retriedClaimed, ok, err)
	}
	if err := repository.Within(ctx, func(w automation.Writer) error {
		_, err := w.CompleteAnalysis(ctx, retriedClaimed)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	retriedFinished := requireTaskClock(t, ctx, pool, "analysis", retried.ID)
	if retriedFinished.Status != "succeeded" || retriedFinished.StartedAt == nil || retriedFinished.FinishedAt == nil {
		t.Fatal("retry did not close its own lifecycle", retriedFinished)
	}
	preserved := requireTaskClock(t, ctx, pool, "analysis", created.ID)
	if preserved.Status != "succeeded" || preserved.StartedAt == nil || preserved.FinishedAt == nil ||
		!preserved.StartedAt.Equal(*finished.StartedAt) || !preserved.FinishedAt.Equal(*finished.FinishedAt) || preserved.StorageBytes != finished.StorageBytes {
		t.Fatal("finishing the retry rewrote the original lifecycle", finished, preserved)
	}
}
