package queue

import (
	"context"
	"os"
	"testing"
	"time"

	"poncis/backend/internal/biz/automation"
	"poncis/backend/internal/biz/tasks"
	redisdata "poncis/backend/internal/data/redis"
)

type prefillClaimedElsewhere struct {
	automation.Repository
	task   automation.PrefillTask
	status string
}

func (r *prefillClaimedElsewhere) Task(context.Context, int64) (automation.PrefillTask, error) {
	return r.task, nil
}

func (r *prefillClaimedElsewhere) ClaimTask(context.Context, int64) (automation.PrefillTask, bool, error) {
	// This worker registered delivery first, but another worker won the database
	// claim before it. Registration must not be confused with execution ownership.
	r.task.Status = r.status
	return r.task, false, nil
}

func TestPrefillWorkerDuplicateClaimDoesNotRetireAnotherExecutionDelivery(t *testing.T) {
	address := os.Getenv("PONCIS_REDIS_TEST_ADDRESS")
	if address == "" {
		t.Skip("requires isolated Redis")
	}
	if address != "127.0.0.1:56380" {
		t.Fatal("refusing non-isolated Redis address")
	}
	store := redisdata.New(address, "")
	t.Cleanup(func() { _ = store.Close() })
	for _, status := range []string{"running", "failed", "cancelled"} {
		t.Run(status, func(t *testing.T) {
			actor := time.Now().UnixNano()
			repo := &prefillClaimedElsewhere{task: automation.PrefillTask{Base: tasks.Base{ID: 100, ProjectID: 20, InitiatedBy: actor, Status: "queued", QueuedAt: time.UnixMilli(1780000000100)}}, status: status}
			service, _ := automation.NewService(repo, nil, nil, nil)
			buffer, err := redisdata.NewPrefillResults(store, time.Minute)
			if err != nil {
				t.Fatal(err)
			}
			worker := &TaskWorker{Automation: service, PrefillResults: buffer}
			if err := worker.runPrefill(context.Background(), 100, 1, false); err != nil {
				t.Fatal(err)
			}
			if func() bool {
				values, err := buffer.AvailableMany(context.Background(), []tasks.Metadata{repo.task.Metadata()})
				if err != nil {
					t.Fatal(err)
				}
				return values[100]
			}() != (status == "running") {
				t.Fatal("duplicate worker cleared an active delivery or retained a failed one", status)
			}
			if status != "running" {
				return
			}
			published := repo.task
			published.Status = tasks.StatusSucceeded
			published.Result = &automation.ModelResult{Items: []automation.Item{{Translation: "proposal"}}}
			if err := buffer.Store(context.Background(), published); err != nil {
				t.Fatal(err)
			}
			repo.task.Status, repo.status = "succeeded", "succeeded"
			if err := worker.runPrefill(context.Background(), 100, 1, false); err != nil {
				t.Fatal(err)
			}
			if value, exists, err := buffer.Result(context.Background(), repo.task.Metadata()); err != nil || !exists || value.Result == nil {
				t.Fatal("terminal duplicate removed the published result")
			}
		})
	}
}
