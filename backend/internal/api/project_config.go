package api

import (
	"github.com/gin-gonic/gin"

	"poncis/backend/internal/biz/iam"
	"poncis/backend/internal/biz/project"
)

func (a *API) registerProjectConfig(g *gin.RouterGroup) {
	g.PATCH("/project-sets/:id", a.respond(200, a.editWorkConfig))
	g.PATCH("/projects/:id", a.respond(200, a.editChapterConfig))
	g.PATCH("/targets/:id", a.respond(200, a.editTargetConfig))
	g.POST("/projects/:id/targets", a.respond(201, a.ensureChapterTarget))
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
		Name            *string   `json:"name"`
		Description     *string   `json:"description"`
		SourceLanguage  *string   `json:"source_language"`
		Tags            *[]string `json:"tags"`
		Status          *string   `json:"status"`
		ExpectedVersion *int64    `json:"expected_version"`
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
		Tags:            in.Tags,
		Status:          in.Status,
		ExpectedVersion: expected,
	})
	if err != nil {
		return nil, err
	}
	return chapterView(chapter), nil
}

// editTargetConfig rewrites one target description.
func (a *API) editTargetConfig(c *gin.Context) (any, error) {
	in, err := decode[struct {
		Description     string `json:"description"`
		ExpectedVersion *int64 `json:"expected_version"`
	}](c)
	if err != nil {
		return nil, err
	}
	expected, err := requiredVersion(in.ExpectedVersion, false)
	if err != nil {
		return nil, err
	}
	target, err := a.ProjectConfig.EditTarget(c.Request.Context(), serverActor(c), project.TargetEdit{
		ID:              requestID(c.Param("id")),
		Description:     in.Description,
		ExpectedVersion: expected,
	})
	if err != nil {
		return nil, err
	}
	return targetView(target), nil
}

// ensureChapterTarget keeps the existing compatibility body: the language code must already be the
// project's target language, and the offered description changes nothing.
func (a *API) ensureChapterTarget(c *gin.Context) (any, error) {
	in, err := decode[struct {
		LanguageCode string `json:"language_code"`
		Description  string `json:"description"`
	}](c)
	if err != nil {
		return nil, err
	}
	target, err := a.ProjectConfig.EnsureTarget(c.Request.Context(), requestID(c.Param("id")), in.LanguageCode)
	if err != nil {
		return nil, err
	}
	return targetView(target), nil
}

// authorizeProjectConfig declares the entry policy of the configuration writes: each route names the
// resource it changes, one resolution yields the real scope, and project management decides once.
func (a *API) authorizeProjectConfig(c *gin.Context) (bool, error) {
	route := c.Request.Method + " " + c.FullPath()
	var resource iam.Resource
	switch route {
	case "PATCH /api/project-sets/:id":
		resource = iam.Resource{Kind: iam.ResourceProjectSet, ID: requestID(c.Param("id"))}
	case "PATCH /api/projects/:id", "POST /api/projects/:id/targets":
		resource = iam.Resource{Kind: iam.ResourceProject, ID: requestID(c.Param("id"))}
	case "PATCH /api/targets/:id":
		resource = iam.Resource{Kind: iam.ResourceTarget, ID: requestID(c.Param("id"))}
	default:
		return false, nil
	}
	scope, err := a.Access.Resolve(c.Request.Context(), resource)
	if err != nil {
		return true, err
	}
	return true, a.Access.Authorize(c.Request.Context(), serverActor(c), scope, iam.ManageProject)
}
