package api

import (
	"context"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/gin-gonic/gin"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/tasks"
)

type detailAvailabilityRepository struct {
	tasks.Repository
	detail tasks.Detail
}

func (r *detailAvailabilityRepository) Detail(context.Context, tasks.Access, int64, tasks.Filter) (tasks.Detail, error) {
	value := r.detail
	value.Items = append([]tasks.Item(nil), value.Items...)
	return value, nil
}

type detailAvailabilitySource struct {
	lookups []int64
	actors  []int64
}

func (s *detailAvailabilitySource) AvailableMany(_ context.Context, identities []tasks.Metadata) (map[int64]bool, error) {
	out := map[int64]bool{}
	for _, meta := range identities {
		s.lookups, s.actors = append(s.lookups, meta.ID), append(s.actors, meta.InitiatedBy)
		out[meta.ID] = meta.ID == 1
	}
	return out, nil
}

func TestTaskDetailFiltersPrefillAndAnalysisCandidatesByActualMemoryLifetime(t *testing.T) {
	repo := &detailAvailabilityRepository{detail: tasks.Detail{Group: tasks.Group{InitiatedBy: 7}, Items: []tasks.Item{
		{Target: tasks.Target{TaskID: 1}, Kind: "prefill", Status: "succeeded", Available: true},
		{Target: tasks.Target{TaskID: 2}, Kind: "prefill", Status: "succeeded", Available: true},
		{Target: tasks.Target{TaskID: 3}, Kind: "prefill", Status: "succeeded", Available: false},
		{Target: tasks.Target{TaskID: 4}, Kind: "analysis", Status: "succeeded", Available: true},
		{Target: tasks.Target{TaskID: 5}, Kind: "export", Status: "succeeded", Available: true},
		{Target: tasks.Target{TaskID: 6}, Kind: "analysis", Status: "succeeded", Available: false},
	}}}
	cache := &detailAvailabilitySource{}
	service, _ := tasks.NewService(repo, taskControlFixture{}, tasks.ResultSource{Kind: tasks.KindPrefill, Availability: cache})
	a := &API{Dependencies: Dependencies{Tasks: service}}
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("GET", "/api/tasks/10", nil)
	c.Params = gin.Params{{Key: "id", Value: "10"}}
	c.Set("taskAccess", tasks.Access{Actor: biz.Actor{ID: 7}})
	c.Set("taskFilter", tasks.Filter{})
	value, err := a.readTask(c)
	if err != nil {
		t.Fatal(err)
	}
	got := value.(tasks.Detail)
	available := make([]bool, len(got.Items))
	for i, item := range got.Items {
		available[i] = item.Available
	}
	// A succeeded analysis is not proof that a result is still retained: without its own buffer the
	// detail must not advertise one. Exports keep their durable artifact availability.
	if !reflect.DeepEqual(available, []bool{true, false, false, false, true, false}) || !reflect.DeepEqual(cache.lookups, []int64{1, 2}) || !reflect.DeepEqual(cache.actors, []int64{7, 7}) {
		t.Fatal("detail advertised expired results, broadened ownership or changed other task types", available, cache.lookups, cache.actors)
	}
	a.Tasks, _ = tasks.NewService(repo, taskControlFixture{})
	value, err = a.readTask(c)
	if err != nil || value.(tasks.Detail).Items[0].Available || value.(tasks.Detail).Items[1].Available {
		t.Fatal("an absent transport advertised recoverable prefill results", value, err)
	}
}
