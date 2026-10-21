package api

import (
	"github.com/gin-gonic/gin"

	"poncis/backend/internal/biz/iam"
	"poncis/backend/internal/biz/project"
)

func (a *API) registerProjectConfig(g *gin.RouterGroup) {
	g.PATCH("/project-sets/:id", a.respond(200, a.requirePermission(iam.ResourceProjectSet, iam.ManageProject), a.editWorkConfig))
	g.PATCH("/projects/:id", a.respond(200, a.requirePermission(iam.ResourceProject, iam.ManageProject), a.editChapterConfig))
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
		SourceLanguage  *string `json:"source_language"`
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
		SourceLanguage:  in.SourceLanguage,
		Status:          in.Status,
		ExpectedVersion: expected,
	})
	if err != nil {
		return nil, err
	}
	return chapterView(chapter), nil
}
