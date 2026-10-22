package api

import (
	"time"

	"github.com/gin-gonic/gin"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/iam"
	"poncis/backend/internal/biz/project"
)

func (a *API) registerProjects(g *gin.RouterGroup) {
	g.GET("/project-sets", a.respond(200, a.authorizeTeamFilter(false), a.listWorks))
	g.POST("/project-sets", a.respond(201, a.authorizeWorkCreation, a.createWork))
	g.GET("/project-sets/:id", a.respond(200, a.requirePermission(iam.ResourceProjectSet, iam.ReadProject), a.readWork))
	g.PATCH("/project-sets/:id", a.respond(200, a.requirePermission(iam.ResourceProjectSet, iam.ManageProject), a.editWorkConfig))
	g.GET("/projects", a.respond(200, a.authorizeTeamFilter(false), a.listChapters))
	g.POST("/projects", a.respond(201, a.authorizeChapterCreation, a.createChapter))
	g.GET("/projects/:id", a.respond(200, a.requirePermission(iam.ResourceProject, iam.ReadProject), a.readChapter))
	g.PATCH("/projects/:id", a.respond(200, a.requirePermission(iam.ResourceProject, iam.ManageProject), a.editChapterConfig))
	g.GET("/projects/:id/statistics", a.respond(200, a.requirePermission(iam.ResourceProject, iam.ReadProject), a.readProjectStatistics))
	g.GET("/me/recent-projects", a.respond(200, a.authorizeTeamFilter(true), a.listRecentChapters))
}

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

func workView(value project.Work) workResponse { return workResponse(value) }

// chapterView keeps the inherited language pair and the collection label.
func chapterView(value project.Chapter) chapterResponse { return chapterResponse(value) }

// listWorks pages the works visible to the actor, optionally narrowed to an authorized team.
func (a *API) listWorks(c *gin.Context) (any, error) {
	teamID := requestID(c.Query("team_id"))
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
	return workDetailsResponse{ProjectSet: workView(work), Permissions: authorizedScope(c).Capabilities.Permissions}, nil
}

// listChapters pages the chapters visible to the actor, optionally narrowed to an authorized team.
func (a *API) listChapters(c *gin.Context) (any, error) {
	teamID := requestID(c.Query("team_id"))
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
	return chapterDetailsResponse{
		Project:     chapterView(details.Chapter),
		ProjectSet:  workView(details.Work),
		Permissions: authorizedScope(c).Capabilities.Permissions,
	}, nil
}

func (a *API) readProjectStatistics(c *gin.Context) (any, error) {
	value, err := a.Projects.Statistics(c.Request.Context(), requestID(c.Param("id")))
	if err != nil {
		return nil, err
	}
	return projectStatisticsResponse(value), nil
}

// listRecentChapters publishes the caller's recent chapters in the authorized team.
func (a *API) listRecentChapters(c *gin.Context) (any, error) {
	teamID := requestID(c.Query("team_id"))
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

type workCreateInput struct {
	TeamID         int64  `json:"team_id,string"`
	Name           string `json:"name"`
	Description    string `json:"description"`
	SourceLanguage string `json:"source_language"`
	TargetLanguage string `json:"target_language"`
}

type chapterCreateInput struct {
	ProjectSetID int64  `json:"project_set_id,string"`
	Name         string `json:"name"`
	Description  string `json:"description"`
}

// createWork stores one work from the input the entry already validated.
func (a *API) createWork(c *gin.Context) (any, error) {
	in := c.MustGet("workCreateInput").(workCreateInput)
	work, err := a.ProjectCreation.CreateWork(c.Request.Context(), project.WorkDraft(in))
	if err != nil {
		return nil, err
	}
	return workView(work), nil
}

// createChapter stores one chapter from the input the entry already validated; the creating
// account comes from the session.
func (a *API) createChapter(c *gin.Context) (any, error) {
	in := c.MustGet("chapterCreateInput").(chapterCreateInput)
	chapter, err := a.ProjectCreation.CreateChapter(c.Request.Context(), serverActor(c), project.ChapterDraft(in))
	if err != nil {
		return nil, err
	}
	return chapterView(chapter), nil
}

func (a *API) authorizeWorkCreation(c *gin.Context) error {
	in, err := decode[workCreateInput](c)
	if err != nil {
		return err
	}
	if err = requireID(in.TeamID); err != nil {
		return err
	}
	scope, err := a.Access.Resolve(c.Request.Context(), iam.Resource{Kind: iam.ResourceTeam, ID: in.TeamID})
	if err != nil {
		return err
	}
	if err = a.Access.Authorize(c.Request.Context(), serverActor(c), scope, iam.CreateProject); err != nil {
		return err
	}
	c.Set("workCreateInput", in)
	return nil
}

func (a *API) authorizeChapterCreation(c *gin.Context) error {
	in, err := decode[chapterCreateInput](c)
	if err != nil {
		return err
	}
	if err = requireID(in.ProjectSetID); err != nil {
		return err
	}
	scope, err := a.Access.Resolve(c.Request.Context(), iam.Resource{Kind: iam.ResourceProjectSet, ID: in.ProjectSetID})
	if err != nil {
		return err
	}
	if err = a.Access.Authorize(c.Request.Context(), serverActor(c), scope, iam.CreateProject); err != nil {
		return err
	}
	c.Set("chapterCreateInput", in)
	return nil
}

// editWorkConfig sends the whole work metadata; the languages stay optional and the command merges
// them. The name and description are full values, exactly as the existing route sends them.
func (a *API) editWorkConfig(c *gin.Context) (any, error) {
	in, err := decode[struct {
		Name            string  `json:"name"`
		Description     string  `json:"description"`
		SourceLanguage  *string `json:"source_language"`
		TargetLanguage  *string `json:"target_language"`
		ExpectedVersion *int64  `json:"expected_version"`
	}](c)
	if err != nil {
		return nil, err
	}
	expected, err := requiredVersion(in.ExpectedVersion, false)
	if err != nil {
		return nil, err
	}
	work, err := a.ProjectConfig.EditWork(c.Request.Context(), project.WorkEdit{
		ID:              requestID(c.Param("id")),
		Name:            in.Name,
		Description:     in.Description,
		SourceLanguage:  in.SourceLanguage,
		TargetLanguage:  in.TargetLanguage,
		ExpectedVersion: expected,
	})
	if err != nil {
		return nil, err
	}
	return workView(work), nil
}

// editChapterConfig merges the offered chapter fields; the command validates the result.
func (a *API) editChapterConfig(c *gin.Context) (any, error) {
	in, err := decode[struct {
		Name            *string `json:"name"`
		Description     *string `json:"description"`
		Status          *string `json:"status"`
		ExpectedVersion *int64  `json:"expected_version"`
	}](c)
	if err != nil {
		return nil, err
	}
	expected, err := requiredVersion(in.ExpectedVersion, false)
	if err != nil {
		return nil, err
	}
	chapter, err := a.ProjectConfig.EditChapter(c.Request.Context(), serverActor(c), project.ChapterEdit{
		ID:              requestID(c.Param("id")),
		Name:            in.Name,
		Description:     in.Description,
		Status:          in.Status,
		ExpectedVersion: expected,
	})
	if err != nil {
		return nil, err
	}
	return chapterView(chapter), nil
}
