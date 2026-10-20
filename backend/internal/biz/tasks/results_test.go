package tasks

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"poncis/backend/internal/biz"
)

type availabilityProbe struct {
	calls int
	ids   []int64
	actor int64
	value map[int64]bool
	err   error
}

func (p *availabilityProbe) AvailableMany(_ context.Context, ids []int64, actor int64) (map[int64]bool, error) {
	p.calls++
	p.ids = append([]int64{}, ids...)
	p.actor = actor
	return p.value, p.err
}

func TestTaskResultAvailabilityBatchesEligiblePrivateResults(t *testing.T) {
	analysis := &availabilityProbe{value: map[int64]bool{1: true, 2: false, 3: true}}
	prefill := &availabilityProbe{value: map[int64]bool{5: true}}
	terms := &availabilityProbe{value: map[int64]bool{6: true}}
	service := &Service{results: map[string]ResultAvailability{KindAnalysis: analysis, KindPrefill: prefill, KindTerms: terms}}
	detail := Detail{Group: Group{InitiatedBy: 7}, Items: []Item{
		{Target: Target{TaskID: 1}, Kind: KindAnalysis, Status: StatusSucceeded, Available: true},
		{Target: Target{TaskID: 2}, Kind: KindAnalysis, Status: StatusSucceeded, Available: true},
		{Target: Target{TaskID: 3}, Kind: KindAnalysis, Status: StatusSucceeded},
		{Target: Target{TaskID: 4}, Kind: KindAnalysis, Status: StatusRunning, Available: true},
		{Target: Target{TaskID: 5}, Kind: KindPrefill, Status: StatusSucceeded, Available: true},
		{Target: Target{TaskID: 6}, Kind: KindTerms, Status: StatusSucceeded, Available: true},
		{Target: Target{TaskID: 8}, Kind: KindExport, Status: StatusSucceeded, Available: true},
	}}
	err := service.attachResultAvailability(context.Background(), Access{Actor: biz.Actor{ID: 7}}, &detail)
	if err != nil {
		t.Fatal(err)
	}
	for _, probe := range []*availabilityProbe{analysis, prefill, terms} {
		if probe.calls != 1 || probe.actor != 7 {
			t.Fatalf("availability was not batched for its owner: %+v", probe)
		}
	}
	if !reflect.DeepEqual(analysis.ids, []int64{1, 2}) || !reflect.DeepEqual(prefill.ids, []int64{5}) || !reflect.DeepEqual(terms.ids, []int64{6}) {
		t.Fatal("durable eligibility or success gate was bypassed", analysis.ids, prefill.ids, terms.ids)
	}
	want := []bool{true, false, false, false, true, true, true}
	for i, item := range detail.Items {
		if item.Available != want[i] {
			t.Fatalf("item %d availability=%v, want %v", i, item.Available, want[i])
		}
		if i == 3 && item.Status != StatusRunning {
			t.Fatal("result availability changed durable task state")
		}
	}
}

func TestTaskResultAvailabilityNeverProbesAnotherUsersOutput(t *testing.T) {
	probe := &availabilityProbe{value: map[int64]bool{1: true}}
	service := &Service{results: map[string]ResultAvailability{KindTerms: probe}}
	detail := Detail{Group: Group{InitiatedBy: 7}, Items: []Item{
		{Target: Target{TaskID: 1}, Kind: KindTerms, Status: StatusSucceeded, Available: true},
		{Target: Target{TaskID: 2}, Kind: KindExport, Status: StatusSucceeded, Available: true},
	}}
	if err := service.attachResultAvailability(context.Background(), Access{Actor: biz.Actor{ID: 8, Admin: true}}, &detail); err != nil {
		t.Fatal(err)
	}
	if probe.calls != 0 || detail.Items[0].Available || !detail.Items[1].Available {
		t.Fatal("private proposal ownership or shared export access changed", probe.calls, detail.Items)
	}
}

func TestTaskResultAvailabilityMissingStoreIsUnavailableWithoutChangingState(t *testing.T) {
	service := &Service{}
	detail := Detail{Group: Group{InitiatedBy: 7}, Items: []Item{{Kind: KindPrefill, Status: StatusSucceeded, Available: true}}}
	if err := service.attachResultAvailability(context.Background(), Access{Actor: biz.Actor{ID: 7}}, &detail); err != nil {
		t.Fatal(err)
	}
	if detail.Items[0].Available || detail.Items[0].Status != StatusSucceeded {
		t.Fatal("missing result was confused with task failure", detail.Items[0])
	}
}

func TestTaskResultAvailabilityStoreFailureRemainsServiceError(t *testing.T) {
	failed := errors.New("test result transport failure")
	for _, kind := range []string{KindAnalysis, KindPrefill, KindTerms} {
		t.Run(kind, func(t *testing.T) {
			service := &Service{results: map[string]ResultAvailability{kind: &availabilityProbe{err: failed}}}
			detail := Detail{Group: Group{InitiatedBy: 7}, Items: []Item{{Kind: kind, Status: StatusSucceeded, Available: true}}}
			err := service.attachResultAvailability(context.Background(), Access{Actor: biz.Actor{ID: 7}}, &detail)
			var problem *biz.Error
			if !errors.As(err, &problem) || problem.Code != biz.CodeUnavailable || !errors.Is(err, failed) {
				t.Fatal("transport failure became a successful cache miss", err)
			}
		})
	}
}

func TestTaskResultSourcesRejectInvalidWiring(t *testing.T) {
	probe := &availabilityProbe{}
	for _, sources := range [][]ResultSource{
		{{Kind: KindExport, Availability: probe}},
		{{Kind: KindAnalysis}},
		{{Kind: KindTerms, Availability: probe}, {Kind: KindTerms, Availability: probe}},
	} {
		if _, err := resultSources(sources); err == nil {
			t.Fatal("invalid result dependency wiring accepted", sources)
		}
	}
	if _, err := resultSources([]ResultSource{{Kind: KindAnalysis, Availability: probe}, {Kind: KindPrefill, Availability: probe}, {Kind: KindTerms, Availability: probe}}); err != nil {
		t.Fatal(err)
	}
}
