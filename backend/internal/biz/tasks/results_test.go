package tasks

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"poncis/backend/internal/biz"
)

type availabilityProbe struct {
	calls    int
	metadata []Metadata
	value    map[int64]bool
	err      error
}

func (p *availabilityProbe) AvailableMany(_ context.Context, identities []Metadata) (map[int64]bool, error) {
	p.calls++
	p.metadata = append([]Metadata{}, identities...)
	return p.value, p.err
}

func TestTaskResultAvailabilityBatchesEligiblePrivateResults(t *testing.T) {
	for _, kind := range []string{KindAnalysis, KindPrefill, KindTerms} {
		t.Run(kind, func(t *testing.T) {
			probe := &availabilityProbe{value: map[int64]bool{1: true, 2: false, 3: true}}
			service := &Service{results: map[string]ResultAvailability{kind: probe}}
			queuedAt := time.UnixMilli(1234)
			detail := Detail{Group: Group{Kind: kind, InitiatedBy: 7}, Items: []Item{
				{Target: Target{TaskID: 1, ProjectID: 2}, Kind: kind, Status: StatusSucceeded, QueuedAt: queuedAt, Available: true},
				{Target: Target{TaskID: 2, ProjectID: 3}, Kind: kind, Status: StatusSucceeded, QueuedAt: queuedAt.Add(time.Millisecond), Available: true},
				{Target: Target{TaskID: 3}, Kind: kind, Status: StatusSucceeded},
				{Target: Target{TaskID: 4}, Kind: kind, Status: StatusRunning, Available: true},
			}}
			if err := service.attachResultAvailability(context.Background(), Access{Actor: biz.Actor{ID: 7}}, &detail); err != nil {
				t.Fatal(err)
			}
			want := []Metadata{
				{ID: 1, Kind: kind, ProjectID: 2, InitiatedBy: 7, QueuedAt: queuedAt},
				{ID: 2, Kind: kind, ProjectID: 3, InitiatedBy: 7, QueuedAt: queuedAt.Add(time.Millisecond)},
			}
			if probe.calls != 1 || !reflect.DeepEqual(probe.metadata, want) {
				t.Fatal("durable eligibility or owner batching was bypassed", probe)
			}
			for i, want := range []bool{true, false, false, false} {
				if detail.Items[i].Available != want {
					t.Fatalf("item %d availability=%v, want %v", i, detail.Items[i].Available, want)
				}
			}
			if detail.Items[3].Status != StatusRunning {
				t.Fatal("result availability changed durable task state")
			}
		})
	}
}

func TestResultSourcesRejectInvalidTransportConfiguration(t *testing.T) {
	probe := &availabilityProbe{}
	for _, sources := range [][]ResultSource{
		{{Kind: KindExport, Availability: probe}},
		{{Kind: KindAnalysis}},
		{{Kind: KindTerms, Availability: probe}, {Kind: KindTerms, Availability: probe}},
	} {
		if _, err := resultSources(sources); err == nil {
			t.Fatal("invalid temporary result source accepted", sources)
		}
	}
	sources, err := resultSources([]ResultSource{{Kind: KindAnalysis, Availability: probe}, {Kind: KindPrefill, Availability: probe}, {Kind: KindTerms, Availability: probe}})
	if err != nil || len(sources) != 3 {
		t.Fatal("valid independent result kinds were refused", sources, err)
	}
}

func TestTaskResultAvailabilityNeverProbesAnotherUsersOutput(t *testing.T) {
	probe := &availabilityProbe{value: map[int64]bool{1: true}}
	service := &Service{results: map[string]ResultAvailability{KindTerms: probe}}
	detail := Detail{Group: Group{Kind: KindTerms, InitiatedBy: 7}, Items: []Item{
		{Target: Target{TaskID: 1}, Kind: KindTerms, Status: StatusSucceeded, Available: true},
	}}
	if err := service.attachResultAvailability(context.Background(), Access{Actor: biz.Actor{ID: 8, Admin: true}}, &detail); err != nil {
		t.Fatal(err)
	}
	if probe.calls != 0 || detail.Items[0].Available {
		t.Fatal("private proposal ownership changed", probe.calls, detail.Items)
	}
	detail = Detail{Group: Group{Kind: KindExport, InitiatedBy: 7}, Items: []Item{
		{Target: Target{TaskID: 2}, Kind: KindExport, Status: StatusSucceeded, Available: true},
	}}
	if err := service.attachResultAvailability(context.Background(), Access{Actor: biz.Actor{ID: 8}}, &detail); err != nil || !detail.Items[0].Available {
		t.Fatal("shared export access changed", detail.Items, err)
	}
}

func TestTaskResultAvailabilityStoreFailureRemainsServiceError(t *testing.T) {
	failed := errors.New("test result transport failure")
	for _, kind := range []string{KindAnalysis, KindPrefill, KindTerms} {
		t.Run(kind, func(t *testing.T) {
			service := &Service{results: map[string]ResultAvailability{kind: &availabilityProbe{err: failed}}}
			detail := Detail{Group: Group{Kind: kind, InitiatedBy: 7}, Items: []Item{{Kind: kind, Status: StatusSucceeded, Available: true}}}
			err := service.attachResultAvailability(context.Background(), Access{Actor: biz.Actor{ID: 7}}, &detail)
			var problem *biz.Error
			if !errors.As(err, &problem) || problem.Code != biz.CodeUnavailable || !errors.Is(err, failed) {
				t.Fatal("transport failure became a successful cache miss", err)
			}
		})
	}
}
