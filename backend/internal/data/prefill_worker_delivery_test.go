package data

import (
	"context"
	"testing"
	"time"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"poncis/backend/internal/biz/automation"
	"poncis/backend/internal/biz/tasks"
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
	for _, status := range []string{"running", "failed", "cancelled"} {
		t.Run(status, func(t *testing.T) {
			actor := time.Now().UnixNano()
			repo := &prefillClaimedElsewhere{task: automation.PrefillTask{Base: tasks.Base{ID: 100, ProjectID: 20, InitiatedBy: actor, Status: "queued"}}, status: status}
			service, _ := automation.NewService(repo, nil, nil, nil)
			buffer, err := NewPrefillResults(resultTestStore(t), time.Minute)
			if err != nil {
				t.Fatal(err)
			}
			worker := &PrefillWorker{Service: service, Results: buffer}
			job := &river.Job[PrefillArgs]{Args: PrefillArgs{TaskID: 100}, JobRow: &rivertype.JobRow{Attempt: 1, MaxAttempts: 3}}
			if err := worker.Work(context.Background(), job); err != nil {
				t.Fatal(err)
			}
			if func() bool {
				values, err := buffer.AvailableMany(context.Background(), []int64{100}, actor)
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
			if err := buffer.Store(context.Background(), transportPrefill(100, 20, actor)); err != nil {
				t.Fatal(err)
			}
			repo.task.Status, repo.status = "succeeded", "succeeded"
			if err := worker.Work(context.Background(), job); err != nil {
				t.Fatal(err)
			}
			if value, exists, err := buffer.Result(context.Background(), 100, actor); err != nil || !exists || value.Result == nil {
				t.Fatal("terminal duplicate removed the published result")
			}
		})
	}
}
