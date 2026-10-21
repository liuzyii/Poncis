package tasks

import (
	"context"
	"errors"
	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/iam"
	"testing"
)

type accessRepository struct {
	Repository
	facts AccessFacts
}

func (r *accessRepository) AccessFacts(context.Context, int64, int64) (AccessFacts, error) {
	return r.facts, nil
}

func TestTaskAccessUsesMembershipFactsAndPreservesRevocation(t *testing.T) {
	repo := &accessRepository{facts: AccessFacts{
		Team:     iam.Grant{Exists: true, Active: true, Permissions: []string{iam.ReadProject, iam.ReadPage, iam.EditSource}},
		Projects: map[int64]iam.Grant{1: {}, 2: {Exists: true, Active: false}},
	}}
	service, _ := NewService(repo, &changeController{})
	access, err := service.Capabilities(context.Background(), biz.Actor{ID: 7}, 9)
	if err != nil || !access.Projects[1].Read || !access.Projects[1].Source || access.Projects[2].Read {
		t.Fatal("team inheritance or revoked project override changed", access, err)
	}
	repo.facts.Team.Active = false
	if _, err = service.Capabilities(context.Background(), biz.Actor{ID: 7}, 9); err == nil {
		t.Fatal("revoked team membership still granted task access")
	}
	access, err = service.Capabilities(context.Background(), biz.Actor{ID: 8, Admin: true}, 9)
	if err != nil || !access.Projects[2].Read || !access.Projects[2].Export {
		t.Fatal("administrator did not receive project capabilities", access, err)
	}
}

type changeRepository struct {
	Repository
	read    int
	mutated bool
	items   []Item
	group   Group
}

func (r *changeRepository) RetryCandidates(context.Context, Access, int64) (RetrySelection, error) {
	r.read++
	if r.mutated {
		return RetrySelection{}, errors.New("batch mutated before target snapshot was complete")
	}
	value := r.group
	if value.Kind == "" {
		value = Group{Kind: "analysis", Status: "failed", CanRetry: true}
	}
	selection := RetrySelection{Group: value}
	for _, item := range r.items {
		if item.CanRetry {
			selection.TaskIDs = append(selection.TaskIDs, item.TaskID)
		} else {
			selection.Skipped++
		}
	}
	return selection, nil
}

func (*changeRepository) Detail(context.Context, Access, int64, Filter) (Detail, error) {
	return Detail{}, errors.New("display detail must not supply retry candidates")
}

type changeController struct {
	Controller
	repo *changeRepository
	ids  []int64
}

func (c *changeController) RetryBatch(_ context.Context, _ biz.Actor, _ Admission, ids []int64) (int64, error) {
	c.repo.mutated = true
	c.ids = append(c.ids, ids...)
	return 99, nil
}

func TestBatchRetryFreezesEveryPageAndKeepsSuccessfulResults(t *testing.T) {
	repo := &changeRepository{items: []Item{{Target: Target{TaskID: 1}, Kind: "analysis", CanRetry: true}, {Target: Target{TaskID: 2}, Kind: "analysis", Status: "succeeded"}, {Target: Target{TaskID: 3}, Kind: "analysis", CanRetry: true}}}
	for id := int64(4); id <= 1001; id++ {
		repo.items = append(repo.items, Item{Target: Target{TaskID: id}, Kind: "analysis", Status: "succeeded"})
	}
	control := &changeController{repo: repo}
	service, _ := NewService(repo, control)
	result, err := service.Change(context.Background(), Access{}, 1, true)
	if err != nil || repo.read != 1 || result.Changed != 2 || result.Skipped != 999 || len(control.ids) != 2 || control.ids[0] != 1 || control.ids[1] != 3 || result.Group.Status != "failed" || result.GroupID != 99 {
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
