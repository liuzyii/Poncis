package api

import (
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/automation"
	"poncis/backend/internal/biz/iam"
	"poncis/backend/internal/biz/project"
	"poncis/backend/internal/biz/tasks"
)

func (a *API) registerTasks(g *gin.RouterGroup) {
	g.GET("/tasks", a.respond(200, a.listTasks))
	g.GET("/tasks/:id", a.respond(200, a.readTask))
	g.DELETE("/tasks/:id", a.respond(204, a.deleteTask))
	g.POST("/tasks/:id/cancel", a.respond(200, a.changeTask))
	g.POST("/tasks/:id/retry-failed", a.respond(202, a.changeTask))
	g.POST("/project-sets/:id/extract-terms", a.respond(202, a.extractWorkTerms))
	g.GET("/term-tasks/:id", a.respond(200, a.readTermTask))
	g.POST("/term-tasks/:id/cancel", a.respond(200, a.changeTermTask))
	g.POST("/term-tasks/:id/retry", a.respond(202, a.changeTermTask))
}

func taskFilter(c *gin.Context) (tasks.Filter, error) {
	f := tasks.Filter{Kind: c.DefaultQuery("kind", "all"), Status: c.DefaultQuery("status", "all"), Limit: 20}
	for key, dest := range map[string]*int64{"team_id": &f.TeamID, "project_set_id": &f.ProjectSetID, "project_id": &f.ProjectID, "page_id": &f.PageID, "after": &f.After} {
		if raw, exists := c.GetQuery(key); exists {
			if !validID(raw) {
				return f, invalid("Invalid " + key)
			}
			*dest = requestID(raw)
		}
	}
	if raw, exists := c.GetQuery("limit"); exists {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 500 {
			return f, invalid("Invalid limit")
		}
		f.Limit = n
	}
	if !slices.Contains([]string{"all", tasks.KindAnalysis, tasks.KindPrefill, tasks.KindExport, tasks.KindTerms}, f.Kind) {
		return f, invalid("Invalid task kind")
	}
	statuses := []string{"all", tasks.StatusQueued, tasks.StatusRunning, tasks.StatusSucceeded, tasks.StatusFailed, tasks.StatusCancelled}
	if !slices.Contains(statuses, f.Status) {
		return f, invalid("Invalid task status")
	}
	if _, exists := c.GetQuery("result"); exists {
		return f, invalid("Invalid task result filter")
	}
	if f.Kind == "all" {
		f.Kind = ""
	}
	if f.Status == "all" {
		f.Status = ""
	}
	return f, nil
}

// The entry verifies actual ownership of every requested narrowing. A stale or
// foreign filter must never fall back to the team's complete task list.
func (a *API) authorizeTaskFilter(c *gin.Context, f *tasks.Filter) (tasks.Access, error) {
	ctx := c.Request.Context()
	actor := serverActor(c)
	if f.TeamID <= 0 {
		return tasks.Access{}, invalid("team_id is required")
	}
	access, err := a.Tasks.Capabilities(ctx, actor, f.TeamID)
	if err != nil {
		return access, err
	}
	if f.ProjectSetID != 0 {
		work, err := a.Projects.Work(ctx, f.ProjectSetID)
		if err != nil {
			return access, err
		}
		if work.TeamID != f.TeamID {
			return access, forbidden()
		}
	}
	if f.PageID != 0 {
		owner, err := a.Access.Resolve(ctx, iam.Resource{Kind: iam.ResourcePage, ID: f.PageID})
		if err != nil {
			return access, err
		}
		if f.ProjectID != 0 && f.ProjectID != owner.ID {
			return access, forbidden()
		}
		f.ProjectID = owner.ID
	}
	if f.ProjectID != 0 {
		chapter, err := a.Projects.Chapter(ctx, f.ProjectID)
		if err != nil {
			return access, err
		}
		if chapter.Work.TeamID != f.TeamID || (f.ProjectSetID != 0 && f.ProjectSetID != chapter.Work.ID) || !access.Projects[f.ProjectID].Read {
			return access, forbidden()
		}
	}
	return access, nil
}

func (a *API) authorizeTasks(c *gin.Context) (bool, error) {
	route := c.Request.Method + " " + c.FullPath()
	ctx := c.Request.Context()
	actor := serverActor(c)
	switch route {
	case "GET /api/tasks":
		f, err := taskFilter(c)
		if err != nil {
			return true, err
		}
		access, err := a.authorizeTaskFilter(c, &f)
		if err == nil {
			c.Set("taskAccess", access)
			c.Set("taskFilter", f)
		}
		return true, err
	case "GET /api/tasks/:id", "DELETE /api/tasks/:id", "POST /api/tasks/:id/cancel", "POST /api/tasks/:id/retry-failed":
		id := requestID(c.Param("id"))
		if err := requireID(id); err != nil {
			return true, err
		}
		scope, err := a.Tasks.Scope(ctx, id)
		if err != nil {
			return true, err
		}
		f, err := taskFilter(c)
		if err != nil {
			return true, err
		}
		if f.TeamID != 0 && f.TeamID != scope.TeamID {
			return true, forbidden()
		}
		f.TeamID = scope.TeamID
		if f.ProjectSetID != 0 && f.ProjectSetID != scope.ProjectSetID {
			return true, forbidden()
		}
		access, err := a.authorizeTaskFilter(c, &f)
		if err != nil {
			return true, err
		}
		for _, projectID := range scope.ProjectIDs {
			if !access.Projects[projectID].Read {
				return true, forbidden()
			}
		}
		if f.ProjectID != 0 && !slices.Contains(scope.ProjectIDs, f.ProjectID) {
			return true, forbidden()
		}
		// Scope visibility is checked here; locked task controls and their concrete
		// workflow permissions are enforced by the business command path.
		if route != "GET /api/tasks/:id" && !(tasks.Base{InitiatedBy: scope.InitiatedBy}).OwnedBy(actor) {
			return true, forbidden()
		}
		c.Set("taskAccess", access)
		c.Set("taskFilter", f)
		return true, nil
	case "POST /api/project-sets/:id/extract-terms":
		work, err := a.Projects.Work(ctx, requestID(c.Param("id")))
		if err != nil {
			return true, err
		}
		f := tasks.Filter{TeamID: work.TeamID, ProjectSetID: work.ID}
		access, err := a.authorizeTaskFilter(c, &f)
		if err != nil {
			return true, err
		}
		c.Set("taskAccess", access)
		c.Set("taskWork", work)
		return true, nil
	case "GET /api/term-tasks/:id", "POST /api/term-tasks/:id/cancel", "POST /api/term-tasks/:id/retry":
		value, err := a.TermTasks.Get(ctx, requestID(c.Param("id")))
		if err != nil {
			return true, err
		}
		permission := iam.ReadPage
		var required []string
		if c.Request.Method == "POST" {
			permission = iam.ManageProject
			required = []string{iam.ReadPage}
		}
		if err = a.authorizeTaskProject(ctx, actor, value.ProjectID, permission, required...); err != nil {
			return true, err
		}
		c.Set("termTask", value)
		return true, nil
	}
	return false, nil
}

func (a *API) listTasks(c *gin.Context) (any, error) {
	return a.Tasks.List(c.Request.Context(), c.MustGet("taskAccess").(tasks.Access), c.MustGet("taskFilter").(tasks.Filter))
}
func (a *API) readTask(c *gin.Context) (any, error) {
	access := c.MustGet("taskAccess").(tasks.Access)
	return a.Tasks.Detail(c.Request.Context(), access, requestID(c.Param("id")), c.MustGet("taskFilter").(tasks.Filter))
}
func (a *API) changeTask(c *gin.Context) (any, error) {
	return a.Tasks.Change(c.Request.Context(), c.MustGet("taskAccess").(tasks.Access), requestID(c.Param("id")), strings.HasSuffix(c.FullPath(), "/retry-failed"))
}

func (a *API) deleteTask(c *gin.Context) (any, error) {
	return nil, a.Tasks.Delete(c.Request.Context(), c.MustGet("taskAccess").(tasks.Access), requestID(c.Param("id")))
}

type termTaskResponse struct {
	ID            int64               `json:"id,string"`
	GroupID       int64               `json:"group_id,string"`
	ProjectID     int64               `json:"project_id,string"`
	InitiatedBy   int64               `json:"initiated_by,string"`
	Status        string              `json:"status"`
	Result        *extractionResponse `json:"result"`
	RetryCount    int                 `json:"retry_count"`
	StorageBytes  int64               `json:"storage_bytes"`
	SkippedReason string              `json:"skipped_reason,omitempty"`
	QueuedAt      time.Time           `json:"queued_at"`
	StartedAt     *time.Time          `json:"started_at"`
	FinishedAt    *time.Time          `json:"finished_at"`
}

func termTaskDTO(value automation.TermTask) termTaskResponse {
	out := termTaskResponse{ID: value.ID, GroupID: value.GroupID, ProjectID: value.ProjectID, InitiatedBy: value.InitiatedBy, Status: value.Status, RetryCount: value.RetryCount, StorageBytes: value.StorageBytes, SkippedReason: value.SkippedReason, QueuedAt: value.QueuedAt, StartedAt: value.StartedAt, FinishedAt: value.FinishedAt}
	if value.Result != nil {
		result := extractionDTO(*value.Result)
		out.Result = &result
	}
	return out
}
func (a *API) readTermTask(c *gin.Context) (any, error) {
	value := c.MustGet("termTask").(automation.TermTask)
	if value.InitiatedBy != serverActor(c).ID {
		value.Result = nil
	}
	return termTaskDTO(value), nil
}
func (a *API) changeTermTask(c *gin.Context) (any, error) {
	value, err := a.TermTasks.Change(c.Request.Context(), serverActor(c), requestID(c.Param("id")), strings.HasSuffix(c.FullPath(), "/retry"))
	if err != nil {
		return nil, err
	}
	return termTaskDTO(value), nil
}
func (a *API) extractWorkTerms(c *gin.Context) (any, error) {
	in, err := decode[struct {
		ProjectIDs []string `json:"project_ids"`
	}](c)
	if err != nil {
		return nil, err
	}
	access := c.MustGet("taskAccess").(tasks.Access)
	work := c.MustGet("taskWork").(project.Work)
	selected := map[int64]bool{}
	for _, raw := range in.ProjectIDs {
		if !validID(raw) || selected[requestID(raw)] {
			return nil, invalid("Invalid project_ids")
		}
		selected[requestID(raw)] = true
	}
	chapters := []project.Chapter{}
	var after int64
	for {
		page, err := a.Projects.Chapters(c.Request.Context(), serverActor(c), work.TeamID, biz.Page{After: after, Limit: 500})
		if err != nil {
			return nil, err
		}
		for _, chapter := range page.Items {
			if chapter.ProjectSetID == work.ID && chapter.Status != "archived" && (in.ProjectIDs == nil || selected[chapter.ID]) && access.Projects[chapter.ID].Read && access.Projects[chapter.ID].Manage {
				chapters = append(chapters, chapter)
				delete(selected, chapter.ID)
			}
		}
		if page.NextCursor == 0 {
			break
		}
		after = page.NextCursor
	}
	if len(selected) > 0 {
		return nil, forbidden()
	}
	if len(chapters) == 0 {
		return nil, invalid("No manageable chapters selected")
	}
	sort.Slice(chapters, func(i, j int) bool {
		if chapters[i].CreatedAt.Equal(chapters[j].CreatedAt) {
			return chapters[i].ID < chapters[j].ID
		}
		return chapters[i].CreatedAt.Before(chapters[j].CreatedAt)
	})
	projects := make([]automation.TermTaskProject, 0, len(chapters))
	for _, chapter := range chapters {
		projects = append(projects, automation.TermTaskProject{ID: chapter.ID, Name: chapter.Name, SkipEmpty: true})
	}
	groupID, err := a.TermTasks.Start(c.Request.Context(), serverActor(c), work.ID, projects)
	if err != nil {
		return nil, err
	}
	return gin.H{"group_id": strconv.FormatInt(groupID, 10)}, nil
}
