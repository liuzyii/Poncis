package api

import (
	"time"

	"github.com/gin-gonic/gin"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/iam"
	"poncis/backend/internal/biz/project"
)

type workResponse struct {
	ID             int64  `json:"id,string"`
	TeamID         int64  `json:"team_id,string"`
	Name           string `json:"name"`
	Description    string `json:"description"`
	SourceLanguage string `json:"source_language"`
	TargetLanguage string `json:"target_language"`
	Version        int64  `json:"version"`
}
type chapterResponse struct {
	ID              int64     `json:"id,string"`
	TeamID          int64     `json:"team_id,string"`
	ProjectSetID    int64     `json:"project_set_id,string"`
	TermEnabled     bool      `json:"term_enabled"`
	Name            string    `json:"name"`
	Description     string    `json:"description"`
	SourceLanguage  string    `json:"source_language"`
	CollectionLabel string    `json:"collection_label"`
	SourceTitle     *string   `json:"source_title"`
	TargetTitle     *string   `json:"target_title"`
	Tags            []string  `json:"tags"`
	Status          string    `json:"status"`
	CreatedAt       time.Time `json:"created_at"`
	Version         int64     `json:"version"`
}
type targetResponse struct {
	ID           int64  `json:"id,string"`
	ProjectID    int64  `json:"project_id,string"`
	LanguageCode string `json:"language_code"`
	Description  string `json:"description"`
	Version      int64  `json:"version"`
}
type workDetailsResponse struct {
	ProjectSet  workResponse `json:"project_set"`
	Permissions []string     `json:"permissions"`
}
type chapterDetailsResponse struct {
	Project     chapterResponse  `json:"project"`
	ProjectSet  workResponse     `json:"project_set"`
	Targets     []targetResponse `json:"targets"`
	Permissions []string         `json:"permissions"`
}

type projectStatisticsResponse struct {
	PageCount             int64 `json:"page_count"`
	SourceCount           int64 `json:"source_count"`
	TranslatedCount       int64 `json:"translated_count"`
	SelectedCount         int64 `json:"selected_count"`
	SourceCharacters      int64 `json:"source_characters"`
	TranslationCharacters int64 `json:"translation_characters"`
	StorageBytes          int64 `json:"storage_bytes"`
	UnmeasuredAssets      int64 `json:"unmeasured_assets"`
}
type recentChapterResponse struct {
	chapterResponse
	ProjectSetName string    `json:"project_set_name"`
	LastEditedAt   time.Time `json:"last_edited_at"`
}

func workView(value project.Work) workResponse {
	return workResponse{
		ID:             value.ID,
		TeamID:         value.TeamID,
		Name:           value.Name,
		Description:    value.Description,
		SourceLanguage: value.SourceLanguage,
		TargetLanguage: value.TargetLanguage,
		Version:        value.Version,
	}
}

// chapterView keeps the optional original titles absent and the tag list non-nil.
func chapterView(value project.Chapter) chapterResponse {
	return chapterResponse{
		ID:              value.ID,
		TeamID:          value.TeamID,
		ProjectSetID:    value.ProjectSetID,
		TermEnabled:     true,
		Name:            value.Name,
		Description:     value.Description,
		SourceLanguage:  value.SourceLanguage,
		CollectionLabel: value.CollectionLabel,
		SourceTitle:     value.SourceTitle,
		TargetTitle:     value.TargetTitle,
		Tags:            append([]string{}, value.Tags...),
		Status:          value.Status,
		CreatedAt:       value.CreatedAt,
		Version:         value.Version,
	}
}

func targetView(value project.Target) targetResponse {
	return targetResponse{
		ID:           value.ID,
		ProjectID:    value.ProjectID,
		LanguageCode: value.LanguageCode,
		Description:  value.Description,
		Version:      value.Version,
	}
}

// registerProjectReads owns the read endpoints of works, chapters, targets and recent edits.
func (a *API) registerProjectReads(g *gin.RouterGroup) {
	g.GET("/project-sets", a.respond(200, a.listWorks))
	g.GET("/project-sets/:id", a.respond(200, a.readWork))
	g.GET("/projects", a.respond(200, a.listChapters))
	g.GET("/projects/:id", a.respond(200, a.readChapter))
	g.GET("/projects/:id/targets", a.respond(200, a.listChapterTargets))
	g.GET("/projects/:id/statistics", a.respond(200, a.readProjectStatistics))
	g.GET("/me/recent-projects", a.respond(200, a.listRecentChapters))
}

// listWorks pages the works the entry authorized; the bound filter is empty without a team.
func (a *API) listWorks(c *gin.Context) (any, error) {
	teamID := c.MustGet("projectTeamFilter").(int64)
	return pageResponse(c, func(page biz.Page) (biz.PageResult[project.Work], error) {
		return a.Projects.Works(c.Request.Context(), serverActor(c), teamID, page)
	}, workView)
}

// readWork publishes the work with the capabilities the entry already decided.
func (a *API) readWork(c *gin.Context) (any, error) {
	work, err := a.Projects.Work(c.Request.Context(), requestID(c.Param("id")))
	if err != nil {
		return nil, err
	}
	capabilities := c.MustGet("projectCapabilities").(iam.Capabilities)
	return workDetailsResponse{ProjectSet: workView(work), Permissions: capabilities.Permissions}, nil
}

// listChapters pages the readable chapters of the bound team, which may be no team at all.
func (a *API) listChapters(c *gin.Context) (any, error) {
	teamID := c.MustGet("projectTeamFilter").(int64)
	return pageResponse(c, func(page biz.Page) (biz.PageResult[project.Chapter], error) {
		return a.Projects.Chapters(c.Request.Context(), serverActor(c), teamID, page)
	}, chapterView)
}

// readChapter publishes one chapter with its work, that project's targets and the entry's
// capabilities.
func (a *API) readChapter(c *gin.Context) (any, error) {
	details, err := a.Projects.Chapter(c.Request.Context(), requestID(c.Param("id")))
	if err != nil {
		return nil, err
	}
	targets := mapItems(details.Targets, targetView)
	capabilities := c.MustGet("projectCapabilities").(iam.Capabilities)
	return chapterDetailsResponse{
		Project:     chapterView(details.Chapter),
		ProjectSet:  workView(details.Work),
		Targets:     targets,
		Permissions: capabilities.Permissions,
	}, nil
}

// listChapterTargets publishes the targets of one project.
func (a *API) listChapterTargets(c *gin.Context) (any, error) {
	targets, err := a.Projects.Targets(c.Request.Context(), requestID(c.Param("id")))
	if err != nil {
		return nil, err
	}
	return mapItems(targets, targetView), nil
}

func (a *API) readProjectStatistics(c *gin.Context) (any, error) {
	value, err := a.Projects.Statistics(c.Request.Context(), requestID(c.Param("id")))
	if err != nil {
		return nil, err
	}
	return projectStatisticsResponse{
		PageCount: value.PageCount, SourceCount: value.SourceCount,
		TranslatedCount: value.TranslatedCount, SelectedCount: value.SelectedCount,
		SourceCharacters: value.SourceCharacters, TranslationCharacters: value.TranslationCharacters,
		StorageBytes: value.StorageBytes, UnmeasuredAssets: value.UnmeasuredAssets,
	}, nil
}

// listRecentChapters publishes the caller's own recent chapters of the bound team.
func (a *API) listRecentChapters(c *gin.Context) (any, error) {
	teamID := c.MustGet("projectTeamFilter").(int64)
	chapters, err := a.Projects.Recent(c.Request.Context(), serverActor(c), teamID)
	if err != nil {
		return nil, err
	}
	out := make([]recentChapterResponse, 0, len(chapters))
	for _, chapter := range chapters {
		out = append(out, recentChapterResponse{
			chapterResponse: chapterView(chapter.Chapter),
			ProjectSetName:  chapter.ProjectSetName,
			LastEditedAt:    chapter.LastEditedAt,
		})
	}
	return out, nil
}

// authorizeProjectReads declares the entry policy of the migrated project reads. A list may narrow
// to one team, which needs the caller's own active relation; one work and one chapter need project
// reading, and the chapter also publishes the capabilities the entry decided with. Identity always
// comes from the session, so a client cannot name the viewer.
func (a *API) authorizeProjectReads(c *gin.Context) (bool, error) {
	route := c.Request.Method + " " + c.FullPath()
	actor := serverActor(c)
	ctx := c.Request.Context()
	switch route {
	case "GET /api/project-sets", "GET /api/projects":
		teamID := requestID(c.Query("team_id"))
		if teamID == 0 {
			c.Set("projectTeamFilter", int64(0))
			return true, nil
		}
		if err := requireID(teamID); err != nil {
			return true, err
		}
		scope, err := a.Access.Resolve(ctx, iam.Resource{Kind: iam.ResourceTeam, ID: teamID})
		if err != nil {
			return true, err
		}
		if err := a.Access.RequireTeamMember(ctx, actor, scope, ""); err != nil {
			return true, err
		}
		c.Set("projectTeamFilter", teamID)
		return true, nil
	case "GET /api/me/recent-projects":
		// Recent edits are always scoped to one explicit team the caller belongs to.
		teamID := requestID(c.Query("team_id"))
		if err := requireID(teamID); err != nil {
			return true, err
		}
		scope, err := a.Access.Resolve(ctx, iam.Resource{Kind: iam.ResourceTeam, ID: teamID})
		if err != nil {
			return true, err
		}
		if err := a.Access.RequireTeamMember(ctx, actor, scope, ""); err != nil {
			return true, err
		}
		c.Set("projectTeamFilter", teamID)
		return true, nil
	case "GET /api/project-sets/:id":
		scope, err := a.Access.Resolve(ctx, iam.Resource{Kind: iam.ResourceProjectSet, ID: requestID(c.Param("id"))})
		if err != nil {
			return true, err
		}
		capabilities, err := a.Access.Capability(ctx, actor, scope, iam.ReadProject)
		if err != nil {
			return true, err
		}
		c.Set("projectCapabilities", capabilities)
		return true, nil
	case "GET /api/projects/:id":
		scope, err := a.Access.Resolve(ctx, iam.Resource{Kind: iam.ResourceProject, ID: requestID(c.Param("id"))})
		if err != nil {
			return true, err
		}
		capabilities, err := a.Access.Capability(ctx, actor, scope, iam.ReadProject)
		if err != nil {
			return true, err
		}
		c.Set("projectCapabilities", capabilities)
		return true, nil
	case "GET /api/projects/:id/targets", "GET /api/projects/:id/statistics":
		scope, err := a.Access.Resolve(ctx, iam.Resource{Kind: iam.ResourceProject, ID: requestID(c.Param("id"))})
		if err != nil {
			return true, err
		}
		return true, a.Access.Authorize(ctx, actor, scope, iam.ReadProject)
	}
	return false, nil
}
