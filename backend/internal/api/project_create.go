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
	TeamID         int64    `json:"team_id,string"`
	ProjectSetID   int64    `json:"project_set_id,string"`
	Name           string   `json:"name"`
	Description    string   `json:"description"`
	SourceLanguage string   `json:"source_language"`
	Tags           []string `json:"tags"`
}

func (a *API) registerProjectCreation(g *gin.RouterGroup) {
	g.POST("/project-sets", a.respond(201, a.createWork))
	g.POST("/projects", a.respond(201, a.createChapter))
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
		Tags:           in.Tags,
	})
	if err != nil {
		return nil, err
	}
	return chapterView(chapter), nil
}

// authorizeProjectCreation declares the entry policy of the creation routes. A work is created in a
// real team; a chapter is created in a real work, whose ownership the server resolves and the data
// layer then checks against the declared team. Either way one capability decides once.
func (a *API) authorizeProjectCreation(c *gin.Context) (bool, error) {
	route := c.Request.Method + " " + c.FullPath()
	ctx := c.Request.Context()
	actor := serverActor(c)
	switch route {
	case "POST /api/project-sets":
		in, err := decode[workCreateInput](c)
		if err != nil {
			return true, err
		}
		if err = requireID(in.TeamID); err != nil {
			return true, err
		}
		scope, err := a.Access.Resolve(ctx, iam.Resource{Kind: iam.ResourceTeam, ID: in.TeamID})
		if err != nil {
			return true, err
		}
		if err = a.Access.Authorize(ctx, actor, scope, iam.CreateProject); err != nil {
			return true, err
		}
		c.Set("workCreateInput", in)
		return true, nil
	case "POST /api/projects":
		in, err := decode[chapterCreateInput](c)
		if err != nil {
			return true, err
		}
		if err = requireID(in.TeamID); err != nil {
			return true, err
		}
		if err = requireID(in.ProjectSetID); err != nil {
			return true, err
		}
		// The work decides the ownership; the declared team is only checked against it later.
		scope, err := a.Access.Resolve(ctx, iam.Resource{Kind: iam.ResourceProjectSet, ID: in.ProjectSetID})
		if err != nil {
			return true, err
		}
		if err = a.Access.Authorize(ctx, actor, scope, iam.CreateProject); err != nil {
			return true, err
		}
		c.Set("chapterCreateInput", in)
		return true, nil
	}
	return false, nil
}
