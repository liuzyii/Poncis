package tasks

import (
	"context"
	"errors"
	"fmt"
	"poncis/backend/internal/biz"
	"testing"
)

type changeRepository struct {
	Repository
	read    int
	mutated bool
	items   []Item
	group   Group
}

func (r *changeRepository) Detail(_ context.Context, _ Access, _ int64, f Filter) (Detail, error) {
	r.read++
	if r.mutated && r.read < 3 {
		return Detail{}, fmt.Errorf("batch mutated before target snapshot was complete")
	}
	if r.read == 1 {
		value := r.group
		if value.Kind == "" {
			value = Group{Kind: "analysis", Status: "failed", CanRetry: true}
		}
		return Detail{Group: value, Items: r.items[:1], NextCursor: "1"}, nil
	}
	if r.read == 2 {
		value := r.group
		if value.Kind == "" {
			value = Group{Kind: "analysis", Status: "failed", CanRetry: true}
		}
		return Detail{Group: value, Items: r.items[1:]}, nil
	}
	return Detail{Group: Group{Status: "queued"}}, nil
}

type changeController struct {
	Controller
	repo *changeRepository
	ids  []int64
}

func (c *changeController) RetryBatch(_ context.Context, _ biz.Actor, _ Record, ids []int64) (int64, error) {
	c.repo.mutated = true
	c.ids = append(c.ids, ids...)
	return 99, nil
}

func TestBatchRetryDoesNotRequireClientIdempotencyKey(t *testing.T) {
	for _, kind := range []string{"prefill", "analysis", "terms", "export"} {
		repo := &changeRepository{group: Group{Kind: kind, Scope: "project", CanRetry: true}, items: []Item{{Target: Target{TaskID: 1}, Kind: kind, Status: "failed", CanRetry: true}}}
		control := &changeController{repo: repo}
		service, _ := NewService(repo, control)
		result, err := service.Change(context.Background(), Access{}, 1, true)
		if err != nil || result.Changed != 1 {
			t.Fatal("retry without a client key rejected", kind, result, err)
		}
	}
}

func TestBatchRetryFreezesEveryPageAndKeepsSuccessfulResults(t *testing.T) {
	repo := &changeRepository{items: []Item{{Target: Target{TaskID: 1}, Kind: "analysis", CanRetry: true}, {Target: Target{TaskID: 2}, Kind: "analysis", Status: "succeeded"}, {Target: Target{TaskID: 3}, Kind: "analysis", CanRetry: true}}}
	control := &changeController{repo: repo}
	service, _ := NewService(repo, control)
	result, err := service.Change(context.Background(), Access{}, 1, true)
	if err != nil || result.Changed != 2 || result.Skipped != 1 || len(control.ids) != 2 || control.ids[0] != 1 || control.ids[1] != 3 || result.Group.Status != "failed" || result.GroupID != 99 {
		t.Fatal("batch did not preserve its frozen retry scope", result, control.ids, err)
	}
}

func TestGroupSummarizesExecutionWithFiveStates(t *testing.T) {
	for _, tc := range []struct {
		counts Counts
		state  string
	}{
		{Counts{Total: 2, Succeeded: 2}, "succeeded"},
		{Counts{Total: 2, Running: 1, Succeeded: 1}, "running"},
		{Counts{Total: 2, Queued: 1, Succeeded: 1}, "queued"},
		{Counts{Total: 2, Failed: 1, Succeeded: 1}, "failed"},
		{Counts{Total: 2, Cancelled: 2}, "cancelled"},
	} {
		if got := State(tc.counts); got != tc.state {
			t.Fatalf("%+v: %s, want %s", tc.counts, got, tc.state)
		}
	}
}

func TestPageRetryOnlyRequiresDirectDeliveryForInlineInference(t *testing.T) {
	for _, kind := range []string{"analysis", "prefill", "export"} {
		repo := &changeRepository{group: Group{Kind: kind, Scope: "page", CanRetry: kind == "export", DirectRetry: kind != "export"}, items: []Item{{Target: Target{TaskID: 1}, Kind: kind, Status: "failed", CanRetry: true}}}
		control := &changeController{repo: repo}
		service, _ := NewService(repo, control)
		result, err := service.Change(context.Background(), Access{}, 1, true)
		if kind == "export" {
			if err != nil || result.Changed != 1 || len(control.ids) != 1 {
				t.Fatal("page export was mistaken for an ephemeral page result", result, err)
			}
		} else {
			var problem *biz.Error
			if !errors.As(err, &problem) || problem.Code != biz.CodeInvalid || len(control.ids) != 0 {
				t.Fatal("inline output lost its typed delivery error or admitted a retry", kind, err)
			}
		}
	}
}
