package api

import (
	"github.com/gin-gonic/gin"

	"poncis/backend/internal/biz/iam"
	"poncis/backend/internal/biz/project"
)

type workCreateInput struct {
	TeamID         int64  `json:"team_id,string"`
	Name           string `json:"name"`
	Description    string `json:"description"`
	SourceLanguage string `json:"source_language"`
	TargetLanguage string `json:"target_language"`
}
type chapterCreateInput struct {
	TeamID         int64  `json:"team_id,string"`
	ProjectSetID   int64  `json:"project_set_id,string"`
	Name           string `json:"name"`
	Description    string `json:"description"`
	SourceLanguage string `json:"source_language"`
}

func (a *API) registerProjectCreation(g *gin.RouterGroup) {
	g.POST("/project-sets", a.respond(201, a.authorizeWorkCreation, a.createWork))
	g.POST("/projects", a.respond(201, a.authorizeChapterCreation, a.createChapter))
}

// createWork stores one work from the input the entry already validated.
func (a *API) createWork(c *gin.Context) (any, error) {
	in := c.MustGet("workCreateInput").(workCreateInput)
	work, err := a.ProjectCreation.CreateWork(c.Request.Context(), project.WorkDraft{
		TeamID:         in.TeamID,
		Name:           in.Name,
		Description:    in.Description,
		SourceLanguage: in.SourceLanguage,
		TargetLanguage: in.TargetLanguage,
	})
	if err != nil {
		return nil, err
	}
	return workView(work), nil
}

// createChapter stores one chapter from the input the entry already validated; the creating
// account comes from the session.
func (a *API) createChapter(c *gin.Context) (any, error) {
	in := c.MustGet("chapterCreateInput").(chapterCreateInput)
	chapter, err := a.ProjectCreation.CreateChapter(c.Request.Context(), serverActor(c), project.ChapterDraft{
		TeamID:         in.TeamID,
		ProjectSetID:   in.ProjectSetID,
		Name:           in.Name,
		Description:    in.Description,
		SourceLanguage: in.SourceLanguage,
	})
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
	if err = requireID(in.TeamID); err != nil {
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
