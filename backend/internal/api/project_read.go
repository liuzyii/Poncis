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
	Name            string    `json:"name"`
	Description     string    `json:"description"`
	SourceLanguage  string    `json:"source_language"`
	TargetLanguage  string    `json:"target_language"`
	CollectionLabel string    `json:"collection_label"`
	Status          string    `json:"status"`
	CreatedAt       time.Time `json:"created_at"`
	Version         int64     `json:"version"`
}
type workDetailsResponse struct {
	ProjectSet  workResponse `json:"project_set"`
	Permissions []string     `json:"permissions"`
}
type chapterDetailsResponse struct {
	Project     chapterResponse `json:"project"`
	ProjectSet  workResponse    `json:"project_set"`
	Permissions []string        `json:"permissions"`
}

type projectStatisticsResponse struct {
	PageCount             int64 `json:"page_count"`
	SourceCount           int64 `json:"source_count"`
	TranslatedCount       int64 `json:"translated_count"`
	ProofreadCount        int64 `json:"proofread_count"`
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

// chapterView keeps the inherited language pair and the collection label.
func chapterView(value project.Chapter) chapterResponse {
	return chapterResponse{
		ID:              value.ID,
		TeamID:          value.TeamID,
		ProjectSetID:    value.ProjectSetID,
		Name:            value.Name,
		Description:     value.Description,
		SourceLanguage:  value.SourceLanguage,
		TargetLanguage:  value.TargetLanguage,
		CollectionLabel: value.CollectionLabel,
		Status:          value.Status,
		CreatedAt:       value.CreatedAt,
		Version:         value.Version,
	}
}

// registerProjectReads owns the read endpoints of works, chapters and recent edits.
func (a *API) registerProjectReads(g *gin.RouterGroup) {
	g.GET("/project-sets", a.respond(200, a.authorizeProjectFilter(false), a.listWorks))
	g.GET("/project-sets/:id", a.respond(200, a.authorizeProjectDetails(iam.ResourceProjectSet), a.readWork))
	g.GET("/projects", a.respond(200, a.authorizeProjectFilter(false), a.listChapters))
	g.GET("/projects/:id", a.respond(200, a.authorizeProjectDetails(iam.ResourceProject), a.readChapter))
	g.GET("/projects/:id/statistics", a.respond(200, a.requirePermission(iam.ResourceProject, iam.ReadProject), a.readProjectStatistics))
	g.GET("/me/recent-projects", a.respond(200, a.authorizeProjectFilter(true), a.listRecentChapters))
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

// readChapter publishes one chapter with its work and the entry's capabilities.
func (a *API) readChapter(c *gin.Context) (any, error) {
	details, err := a.Projects.Chapter(c.Request.Context(), requestID(c.Param("id")))
	if err != nil {
		return nil, err
	}
	capabilities := c.MustGet("projectCapabilities").(iam.Capabilities)
	return chapterDetailsResponse{
		Project:     chapterView(details.Chapter),
		ProjectSet:  workView(details.Work),
		Permissions: capabilities.Permissions,
	}, nil
}

func (a *API) readProjectStatistics(c *gin.Context) (any, error) {
	value, err := a.Projects.Statistics(c.Request.Context(), requestID(c.Param("id")))
	if err != nil {
		return nil, err
	}
	return projectStatisticsResponse{
		PageCount: value.PageCount, SourceCount: value.SourceCount,
		TranslatedCount: value.TranslatedCount, ProofreadCount: value.ProofreadCount,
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

func (a *API) authorizeProjectFilter(required bool) authorization {
	return func(c *gin.Context) error {
		teamID := requestID(c.Query("team_id"))
		if teamID == 0 && !required {
			c.Set("projectTeamFilter", int64(0))
			return nil
		}
		if err := requireID(teamID); err != nil {
			return err
		}
		scope, err := a.Access.Resolve(c.Request.Context(), iam.Resource{Kind: iam.ResourceTeam, ID: teamID})
		if err != nil {
			return err
		}
		if err = a.Access.RequireTeamMember(c.Request.Context(), serverActor(c), scope, ""); err != nil {
			return err
		}
		c.Set("projectTeamFilter", teamID)
		return nil
	}
}

func (a *API) authorizeProjectDetails(kind iam.ResourceKind) authorization {
	return func(c *gin.Context) error {
		scope, err := a.Access.Resolve(c.Request.Context(), iam.Resource{Kind: kind, ID: requestID(c.Param("id"))})
		if err != nil {
			return err
		}
		capabilities, err := a.Access.Capability(c.Request.Context(), serverActor(c), scope, iam.ReadProject)
		if err != nil {
			return err
		}
		c.Set("projectCapabilities", capabilities)
		return nil
	}
}
