package data_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/automation"
	"poncis/backend/internal/biz/tasks"
	automationdata "poncis/backend/internal/data/postgres/automation"
	tasksdata "poncis/backend/internal/data/postgres/tasks"
	redisdata "poncis/backend/internal/data/redis"
)

func verifyTermRedisReceipts(t *testing.T, ctx context.Context, pool *pgxpool.Pool, actorID int64) {
	t.Helper()
	set, team, project, queue, termPool := termFixture(t, ctx, pool, actorID)
	defer termPool.Close()
	results := termResultFixture(t)
	repo, err := automationdata.NewTermTaskRepository(termPool, queue, results)
	if err != nil {
		t.Fatal(err)
	}
	group := termGroup(t, ctx, pool, actorID, set, project, "queued")
	_, children, err := repo.Group(ctx, group)
	if err != nil || len(children) != 1 {
		t.Fatal(children, err)
	}
	id := children[0].ID
	access := tasks.Access{Actor: biz.Actor{ID: actorID}, TeamID: team,
		Projects: map[int64]tasks.Permissions{project: {Read: true, Manage: true}}}
	taskRepo, err := tasksdata.NewTaskRepository(pool, queue, taskFactory)
	if err != nil {
		t.Fatal(err)
	}
	taskService := taskResultReadService(t, taskRepo, results)
	proposal := &automation.TermExtractionResult{BaseID: 31, Proposals: []automation.ProposedTerm{{Source: "synthetic original"}}}
	rollback := errors.New("rollback after staging temporary result")
	err = repo.Within(ctx, func(w automation.TermTaskWriter) error {
		current, err := w.LockTermTask(ctx, id)
		if err != nil {
			return err
		}
		current, err = w.ClaimTermTask(ctx, current)
		if err != nil {
			return err
		}
		if _, err = w.FinishTermTask(ctx, current, proposal, ""); err != nil {
			return err
		}
		return rollback
	})
	if !errors.Is(err, rollback) {
		t.Fatal(err)
	}
	value, err := repo.Task(ctx, id)
	if err != nil || value.Status != "queued" || value.Result != nil {
		t.Fatal("rolled-back cache body escaped PG gate", value, err)
	}
	detail, err := taskService.Detail(ctx, access, group, tasks.Filter{})
	if err != nil || len(detail.Items) != 1 || detail.Items[0].Available {
		t.Fatal("uncommitted body became applicable", detail, err)
	}
	err = repo.Within(ctx, func(w automation.TermTaskWriter) error {
		current, err := w.LockTermTask(ctx, id)
		if err != nil {
			return err
		}
		current, err = w.ClaimTermTask(ctx, current)
		if err != nil {
			return err
		}
		changed, err := w.FinishTermTask(ctx, current, proposal, "")
		if err == nil && !changed {
			t.Fatal("running term task did not change")
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	value, err = repo.Task(ctx, id)
	if err != nil || value.Status != "succeeded" || value.Result == nil || value.Result.BaseID != 31 {
		t.Fatal("successful private result unavailable", value, err)
	}
	if err = repo.Within(ctx, func(w automation.TermTaskWriter) error {
		changed, err := w.FinishTermTask(ctx, value, nil, "late_failure")
		if changed {
			t.Fatal("successful term task reported a late failure transition")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	detail, err = taskService.Detail(ctx, access, group, tasks.Filter{})
	if err != nil || !detail.Items[0].Available {
		t.Fatal(detail, err)
	}
	// A retained body supplies no authority over durable task metadata.
	cached := value
	cached.RetryCount = 9
	if err := results.Store(ctx, cached); err != nil {
		t.Fatal(err)
	}
	value, err = repo.Task(ctx, id)
	if err != nil || value.ProjectID != project || value.RetryCount != 0 {
		t.Fatal("cached metadata replaced PG receipt", value, err)
	}
	expiring, err := redisdata.NewTermResults(resultTestStore(t), 20*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if err := expiring.Store(ctx, cached); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Second)
	for {
		value, err = repo.Task(ctx, id)
		if err != nil || value.Result == nil || time.Now().After(deadline) {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(5 * time.Millisecond):
		}
	}
	if err != nil || value.Status != "succeeded" || value.Result != nil {
		t.Fatal("expiry rewrote successful receipt", value, err)
	}
	detail, err = taskService.Detail(ctx, access, group, tasks.Filter{})
	if err != nil || detail.Items[0].Available {
		t.Fatal("expired result remained applicable", detail, err)
	}
	// An unavailable Redis is a service error, never a successful expiry response.
	brokenStore := redisdata.New("127.0.0.1:1", "")
	defer brokenStore.Close()
	broken, _ := redisdata.NewTermResults(brokenStore, time.Minute)
	brokenRepo, _ := automationdata.NewTermTaskRepository(termPool, queue, broken)
	_, err = brokenRepo.Task(ctx, id)
	var problem *biz.Error
	if !errors.As(err, &problem) || problem.Code != biz.CodeUnavailable {
		t.Fatal("Redis outage became cache miss", err)
	}
	brokenTaskRepo, _ := tasksdata.NewTaskRepository(pool, queue, taskFactory)
	brokenTasks := taskResultReadService(t, brokenTaskRepo, broken)
	_, err = brokenTasks.Detail(ctx, access, group, tasks.Filter{})
	if !errors.As(err, &problem) || problem.Code != biz.CodeUnavailable {
		t.Fatal("Redis outage became unavailable flag", err)
	}
	writeFailure := termGroup(t, ctx, pool, actorID, set, project, "queued")
	_, pending, err := repo.Group(ctx, writeFailure)
	if err != nil || len(pending) != 1 {
		t.Fatal(pending, err)
	}
	if err = repo.Within(ctx, func(w automation.TermTaskWriter) error {
		var claimErr error
		pending[0], claimErr = w.ClaimTermTask(ctx, pending[0])
		return claimErr
	}); err != nil {
		t.Fatal(err)
	}
	// An old execution must not complete or fail a newly admitted task with the same ID.
	stale := pending[0]
	stale.QueuedAt = stale.QueuedAt.Add(-time.Millisecond)
	if err = repo.Within(ctx, func(w automation.TermTaskWriter) error {
		changed, err := w.FinishTermTask(ctx, stale, proposal, "")
		if changed {
			t.Fatal("an old execution completed a new term task")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	value, err = repo.Task(ctx, pending[0].ID)
	if err != nil || value.Status != "running" || value.Result != nil {
		t.Fatal("old output changed the current term receipt", value, err)
	}
	err = brokenRepo.Within(ctx, func(w automation.TermTaskWriter) error {
		changed, err := w.FinishTermTask(ctx, pending[0], proposal, "")
		if changed {
			t.Fatal("Redis write failure reported a changed receipt")
		}
		return err
	})
	if !errors.As(err, &problem) || problem.Code != biz.CodeUnavailable {
		t.Fatal("Redis write failure committed success", err)
	}
	value, err = repo.Task(ctx, pending[0].ID)
	if err != nil || value.Status != "running" || value.Result != nil {
		t.Fatal("Redis write failure did not roll back receipt", value, err)
	}
	if err = repo.Within(ctx, func(w automation.TermTaskWriter) error {
		changed, err := w.FinishTermTask(ctx, pending[0], nil, "synthetic_failure")
		if err == nil && !changed {
			t.Fatal("running term failure did not change")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	// A late answer for a cancelled child may not create a recoverable result.
	cancelled := termGroup(t, ctx, pool, actorID, set, project, "cancelled")
	_, children, err = repo.Group(ctx, cancelled)
	if err != nil || len(children) != 1 {
		t.Fatal(children, err)
	}
	if err = repo.Within(ctx, func(w automation.TermTaskWriter) error {
		changed, err := w.FinishTermTask(ctx, children[0], proposal, "")
		if changed {
			t.Fatal("cancelled term task reported a changed receipt")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := results.Result(ctx, children[0].Metadata()); err != nil || ok {
		t.Fatal("cancelled task retained late result", ok, err)
	}
}

type resultReadController struct{ tasks.Controller }

func taskResultReadService(t *testing.T, repo tasks.Repository, results tasks.ResultAvailability) *tasks.Service {
	t.Helper()
	service, err := tasks.NewService(repo, resultReadController{}, tasks.ResultSource{Kind: tasks.KindTerms, Availability: results})
	if err != nil {
		t.Fatal(err)
	}
	return service
}
