package api

import (
	"context"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"poncis/backend/internal/biz/iam"
	"poncis/backend/internal/biz/project"
	"poncis/backend/internal/biz/tasks"
)

type taskReadFixture struct {
	tasks.Repository
	filter  tasks.Filter
	reads   int
	access  tasks.Access
	scope   tasks.GroupScope
	group   tasks.Group
	stopped bool
}

func (f *taskReadFixture) AccessFacts(context.Context, int64, int64) (tasks.AccessFacts, error) {
	facts := tasks.AccessFacts{Team: iam.Grant{Exists: true, Active: true}, Projects: map[int64]iam.Grant{}}
	for id, permission := range f.access.Projects {
		grant := iam.Grant{Exists: true, Active: true}
		if permission.Read {
			grant.Permissions = []string{iam.ReadProject, iam.ReadPage}
		}
		facts.Projects[id] = grant
	}
	return facts, nil
}
func (f *taskReadFixture) Scope(context.Context, int64) (tasks.GroupScope, error) {
	return f.scope, nil
}
func (f *taskReadFixture) List(_ context.Context, _ tasks.Access, filter tasks.Filter) (tasks.Page, error) {
	f.reads++
	f.filter = filter
	return tasks.Page{Items: []tasks.Group{}}, nil
}
func (f *taskReadFixture) Detail(_ context.Context, _ tasks.Access, _ int64, filter tasks.Filter) (tasks.Detail, error) {
	f.reads++
	f.filter = filter
	return tasks.Detail{Group: f.group, Items: []tasks.Item{}}, nil
}

func (f *taskReadFixture) CancelGroup(context.Context, tasks.Access, int64) error {
	f.stopped, f.group.Status = true, tasks.StatusCancelled
	return nil
}

func (f *taskReadFixture) RetryCandidates(context.Context, tasks.Access, int64) (tasks.RetrySelection, error) {
	return tasks.RetrySelection{Group: f.group}, nil
}

type taskControlFixture struct{ tasks.Controller }
type taskScopeFixture struct{ iam.AccessRepository }

func (taskScopeFixture) Resolve(_ context.Context, r iam.Resource) (iam.Scope, error) {
	if r.Kind == iam.ResourcePage {
		return iam.Scope{Kind: "project", ID: 31}, nil
	}
	return iam.Scope{Kind: "team", ID: r.ID}, nil
}
func (taskScopeFixture) Grants(context.Context, int64, iam.Scope) (iam.GrantSnapshot, error) {
	return iam.GrantSnapshot{Direct: iam.Grant{Exists: true, Active: true}}, nil
}

type taskProjectFixture struct{ project.Reader }

func (taskProjectFixture) Work(_ context.Context, id int64) (project.Work, error) {
	team := int64(7)
	if id == 99 {
		team = 8
	}
	return project.Work{ID: id, TeamID: team}, nil
}
func (taskProjectFixture) Chapter(_ context.Context, id int64) (project.Chapter, error) {
	return project.Chapter{ID: id, TeamID: 7, ProjectSetID: 11}, nil
}

func TestTaskRoutesKeepCancellationSeparateFromRetry(t *testing.T) {
	for _, test := range []struct {
		action string
		status int
	}{{"cancel", 200}, {"retry-failed", 403}} {
		t.Run(test.action, func(t *testing.T) {
			repo := &taskReadFixture{access: tasks.Access{Projects: map[int64]tasks.Permissions{31: {Read: true}}},
				scope: tasks.GroupScope{TeamID: 7, InitiatedBy: 21, ProjectIDs: []int64{31}},
				group: tasks.Group{ID: 123, Status: tasks.StatusRunning, CanCancel: true, Counts: tasks.Counts{Running: 1}}}
			service, _ := tasks.NewService(repo, taskControlFixture{})
			a := &API{Dependencies: Dependencies{Tasks: service}}
			router := gin.New()
			a.registerTasks(router.Group("/api", func(c *gin.Context) { c.Set("actor", iam.Account{ID: 21}) }))
			response := httptest.NewRecorder()
			router.ServeHTTP(response, httptest.NewRequest("POST", "/api/tasks/123/"+test.action, nil))
			if response.Code != test.status || repo.stopped != (test.action == "cancel") {
				t.Fatal("task route selected the wrong action", response.Code, repo.stopped, response.Body.String())
			}
		})
	}
}

func TestTaskEntryRejectsForeignNarrowingWithoutBroadFallback(t *testing.T) {
	gin.SetMode(gin.ReleaseMode)
	for _, tc := range []struct {
		url    string
		status int
		page   int64
	}{
		{"/api/tasks?team_id=7&page_id=41", 200, 41},
		{"/api/tasks?team_id=7&project_set_id=99", 403, 0},
		{"/api/tasks?team_id=7&page_id=41&project_id=32", 403, 0},
		{"/api/tasks?team_id=7&project_id=31&project_set_id=12", 403, 0},
		{"/api/tasks?team_id=7&project_id=32", 403, 0},
		{"/api/tasks?team_id=7&project_id=broken", 400, 0},
		{"/api/tasks?team_id=7&page_id=", 400, 0},
		{"/api/tasks?team_id=7&status=unknown", 400, 0},
		{"/api/tasks?team_id=7&after=-1", 400, 0},
		{"/api/tasks", 400, 0},
		{"/api/tasks/123?project_id=31&page_id=41", 200, 41},
		{"/api/tasks/123?team_id=8", 403, 0},
	} {
		t.Run(tc.url, func(t *testing.T) {
			repo := &taskReadFixture{access: tasks.Access{TeamID: 7, Projects: map[int64]tasks.Permissions{31: {Read: true}}}, scope: tasks.GroupScope{TeamID: 7, ProjectSetID: 11, ProjectIDs: []int64{31}}}
			service, _ := tasks.NewService(repo, taskControlFixture{})
			access, _ := iam.NewAccessService(taskScopeFixture{})
			projects, _ := project.NewService(taskProjectFixture{})
			a := &API{Dependencies: Dependencies{Tasks: service, Access: access, Projects: projects}}
			router := gin.New()
			g := router.Group("/api", func(c *gin.Context) {
				c.Set("actor", iam.Account{ID: 21})
			})
			a.registerTasks(g)
			response := httptest.NewRecorder()
			router.ServeHTTP(response, httptest.NewRequest("GET", tc.url, nil))
			if response.Code != tc.status {
				t.Fatalf("status %d, want %d: %s", response.Code, tc.status, response.Body.String())
			}
			if tc.status == 200 {
				if repo.reads != 1 || repo.filter.TeamID != 7 || repo.filter.PageID != tc.page || repo.filter.ProjectID != 31 {
					t.Fatal("scope was lost", repo.filter, repo.reads)
				}
			} else if repo.reads != 0 {
				t.Fatal("failed narrowing reached broad task query")
			}
		})
	}
}
