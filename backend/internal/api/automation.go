package api

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/automation"
	"poncis/backend/internal/biz/iam"
)

// automationEntry binds the server-resolved chapter and admission once at the HTTP boundary.
type automationEntry struct {
	ProjectID int64
	FileID    *int64
	Admission automation.Admission
}

type analysisResponse struct {
	ID               int64                       `json:"id,string"`
	ProjectID        int64                       `json:"project_id,string"`
	FileID           int64                       `json:"file_id,string"`
	FileVersionID    int64                       `json:"file_version_id,string"`
	SourceSetVersion int64                       `json:"source_set_version"`
	InitiatedBy      int64                       `json:"initiated_by,string"`
	Arguments        automation.AnalyzeArguments `json:"arguments"`
	Status           string                      `json:"status"`
	FilledCount      int                         `json:"filled_count"`
	SkippedCount     int                         `json:"skipped_count"`
	Error            *string                     `json:"error"`
	CreatedAt        time.Time                   `json:"created_at"`
	Result           *automation.ModelResult     `json:"result"`
	Applied          map[string]string           `json:"applied_items"`
	CapturedSources  []sourceResponse            `json:"captured_sources"`
}

type capturedTranslationResponse struct {
	ID       int64  `json:"id,string"`
	Version  int64  `json:"version"`
	Content  string `json:"content"`
	Selected bool   `json:"selected"`
}

type prefillResponse struct {
	ID                   int64                                   `json:"id,string"`
	ProjectID            int64                                   `json:"project_id,string"`
	FileVersionID        int64                                   `json:"file_version_id,string"`
	SourceSetVersion     int64                                   `json:"source_set_version"`
	FileID               int64                                   `json:"file_id,omitempty,string"`
	PageName             string                                  `json:"page_name,omitempty"`
	TargetID             int64                                   `json:"target_id,string"`
	InitiatedBy          int64                                   `json:"initiated_by,string"`
	Status               string                                  `json:"status"`
	FilledCount          int                                     `json:"filled_count"`
	SkippedCount         int                                     `json:"skipped_count"`
	Attempt              int                                     `json:"attempt"`
	Error                *string                                 `json:"error"`
	CreatedAt            time.Time                               `json:"created_at"`
	Result               *automation.ModelResult                 `json:"result"`
	Applied              map[string]string                       `json:"applied_items"`
	CapturedSources      []sourceResponse                        `json:"captured_sources"`
	CapturedTranslations map[string]*capturedTranslationResponse `json:"captured_translations"`
}

type extractionConflictResponse struct {
	Source   string `json:"source"`
	Existing string `json:"existing"`
	Proposed string `json:"proposed"`
}

type extractionResponse struct {
	BaseID    int64                     `json:"base_id,string"`
	Proposals []automation.ProposedTerm `json:"proposals"`
	Added     struct {
		Count int            `json:"count"`
		Terms []termResponse `json:"terms"`
	} `json:"added"`
	Existed   int                          `json:"existed"`
	Conflicts []extractionConflictResponse `json:"conflicts"`
	Filtered  int                          `json:"filtered"`
	Cached    bool                         `json:"cached"`
}

// registerAutomation exposes existing editing assistance as business actions, without a tool registry.
func (a *API) registerAutomation(g *gin.RouterGroup) {
	g.POST("/files/:id/analysis", a.respond(202, a.startAnalysis))
	g.POST("/projects/:id/analysis", a.respond(202, a.startProjectAnalysis))
	g.GET("/analysis-tasks/:id", a.respond(200, a.readAnalysis))
	g.POST("/analysis-tasks/:id/cancel", a.respond(200, a.changeAnalysis))
	g.POST("/analysis-tasks/:id/retry", a.respond(202, a.changeAnalysis))
	g.POST("/analysis-tasks/:id/apply", a.respond(200, a.applyAnalysis))
	g.POST("/files/:id/prefill", a.respond(202, a.startPrefill))
	g.POST("/projects/:id/prefill", a.respond(202, a.startPrefill))
	g.GET("/prefill-tasks/:id", a.respond(200, a.readPrefill))
	g.POST("/prefill-tasks/:id/cancel", a.respond(200, a.changePrefill))
	g.POST("/prefill-tasks/:id/retry", a.respond(202, a.changePrefill))
	g.POST("/prefill-tasks/:id/apply", a.respond(200, a.applyPrefill))
	g.POST("/projects/:id/extract-terms", a.respond(200, a.extractProjectTerms))
	g.POST("/projects/:id/extracted-terms/apply", a.respond(200, a.applyProjectTerms))
}

// analysisDTO exposes the review result and source baselines without private model metadata.
func analysisDTO(value automation.AnalysisTask) analysisResponse {
	return analysisResponse{
		ID:               value.ID,
		ProjectID:        value.ProjectID,
		FileID:           value.FileID,
		FileVersionID:    value.FileVersionID,
		SourceSetVersion: value.Arguments.SourceSetVersion,
		InitiatedBy:      value.InitiatedBy,
		Arguments: automation.AnalyzeArguments{
			FileVersionID:    value.Arguments.FileVersionID,
			SourceSetVersion: value.Arguments.SourceSetVersion,
			Mode:             value.Arguments.Mode,
			Overwrite:        value.Arguments.Overwrite,
		},
		Status:          value.Status,
		FilledCount:     value.FilledCount,
		SkippedCount:    value.SkippedCount,
		Error:           value.Error,
		CreatedAt:       value.CreatedAt,
		Result:          value.Result,
		Applied:         appliedIDs(value.Applied),
		CapturedSources: mapItems(value.Snapshot.Sources, sourceDTO),
	}
}

// prefillDTO exposes review baselines without the private model input or request metadata.
func prefillDTO(value automation.PrefillTask) prefillResponse {
	out := prefillResponse{
		ID:                   value.ID,
		ProjectID:            value.ProjectID,
		FileVersionID:        value.FileVersionID,
		SourceSetVersion:     value.Input.SourceSetVersion,
		TargetID:             value.TargetID,
		InitiatedBy:          value.InitiatedBy,
		Status:               value.Status,
		FilledCount:          value.FilledCount,
		SkippedCount:         value.SkippedCount,
		Attempt:              value.Attempt,
		Error:                value.Error,
		CreatedAt:            value.CreatedAt,
		Result:               value.Result,
		Applied:              appliedIDs(value.Applied),
		CapturedSources:      []sourceResponse{},
		CapturedTranslations: map[string]*capturedTranslationResponse{},
	}
	for _, source := range value.Input.Sources {
		out.CapturedSources = append(out.CapturedSources, sourceDTO(source.Source))
		var current *capturedTranslationResponse
		if source.Current != nil {
			current = &capturedTranslationResponse{ID: source.Current.ID, Version: source.Current.Version, Content: source.Current.Content, Selected: source.Current.Selected}
		}
		out.CapturedTranslations[strconv.FormatInt(source.Source.ID, 10)] = current
	}
	if value.Input.Context != nil {
		out.FileID = value.Input.Context.CurrentPage.FileID
		out.PageName = value.Input.Context.CurrentPage.Path
	}
	return out
}

// extractionDTO publishes the shared terminology answer with its conflicts.
func extractionDTO(value automation.TermExtractionResult) extractionResponse {
	out := extractionResponse{
		BaseID:    value.BaseID,
		Proposals: value.Proposals,
		Existed:   value.Existed,
		Filtered:  value.Filtered,
		Cached:    value.Cached,
		Conflicts: []extractionConflictResponse{},
	}
	if out.Proposals == nil {
		out.Proposals = []automation.ProposedTerm{}
	}
	out.Added.Count = value.Added.Count
	out.Added.Terms = mapItems(value.Added.Terms, termView)
	for _, conflict := range value.Conflicts {
		out.Conflicts = append(out.Conflicts, extractionConflictResponse{Source: conflict.Source, Existing: conflict.Existing, Proposed: conflict.Proposed})
	}
	return out
}

func appliedIDs(values map[string]int64) map[string]string {
	out := make(map[string]string, len(values))
	for key, id := range values {
		out[key] = strconv.FormatInt(id, 10)
	}
	return out
}

// authorizeAutomation declares the entry policy of the automation routes. A file path is resolved to
// its real chapter, one capability snapshot decides both the permission and the admission flags, and
// the resolved entry is bound for the handler so nothing is re-read below.
func (a *API) authorizeAutomation(c *gin.Context) (bool, error) {
	route := c.Request.Method + " " + c.FullPath()
	ctx := c.Request.Context()
	actor := serverActor(c)
	switch route {
	case "POST /api/files/:id/analysis", "POST /api/files/:id/prefill",
		"POST /api/projects/:id/analysis", "POST /api/projects/:id/prefill", "POST /api/projects/:id/extract-terms", "POST /api/projects/:id/extracted-terms/apply":
		entry := automationEntry{}
		if route == "POST /api/files/:id/analysis" || route == "POST /api/files/:id/prefill" {
			scope, err := a.Access.Resolve(ctx, iam.Resource{Kind: iam.ResourceFile, ID: requestID(c.Param("id"))})
			if err != nil {
				return true, err
			}
			fileID := requestID(c.Param("id"))
			entry.FileID = &fileID
			entry.ProjectID = scope.ID
			if err = a.authorizeEntry(ctx, actor, scope, &entry, route); err != nil {
				return true, err
			}
		} else {
			scope, err := a.Access.Resolve(ctx, iam.Resource{Kind: iam.ResourceProject, ID: requestID(c.Param("id"))})
			if err != nil {
				return true, err
			}
			entry.ProjectID = requestID(c.Param("id"))
			if route == "POST /api/projects/:id/extract-terms" || route == "POST /api/projects/:id/extracted-terms/apply" {
				// Term extraction needs chapter management, and reading the chapter is judged inside that
				// same capability snapshot instead of being asked again.
				capabilities, err := a.Access.Capability(ctx, actor, scope, iam.ManageProject)
				if err != nil {
					return true, err
				}
				if !slices.Contains(capabilities.Permissions, iam.ReadFile) {
					return true, &biz.Error{Code: biz.CodeForbidden, Message: "Permission denied"}
				}
				entry.Admission = automation.Admission{Actor: actor, CanEditSource: slices.Contains(capabilities.Permissions, iam.EditSource), CanEditTranslation: slices.Contains(capabilities.Permissions, iam.EditTranslation)}
			} else if err = a.authorizeEntry(ctx, actor, scope, &entry, route); err != nil {
				return true, err
			}
		}
		entry.Admission.Actor = actor
		c.Set("automationEntry", entry)
		return true, nil
	case "GET /api/analysis-tasks/:id":
		value, err := a.Automation.GetAnalysis(ctx, requestID(c.Param("id")))
		if err != nil {
			return true, err
		}
		if err = a.authorizeTaskProject(ctx, actor, value.ProjectID, iam.ReadFile); err != nil {
			return true, err
		}
		c.Set("automationAnalysis", value)
		return true, nil
	case "POST /api/analysis-tasks/:id/cancel", "POST /api/analysis-tasks/:id/retry", "POST /api/analysis-tasks/:id/apply":
		value, err := a.Automation.GetAnalysis(ctx, requestID(c.Param("id")))
		if err != nil {
			return true, err
		}
		var required []string
		permission := iam.Prefill
		if strings.HasSuffix(route, "/retry") || strings.HasSuffix(route, "/apply") {
			// Retrying is a new admission to read and change originals. Cancellation does not write them.
			required = []string{iam.ReadFile, iam.EditSource}
		}
		if strings.HasSuffix(route, "/apply") {
			permission = iam.EditSource
		}
		if err = a.authorizeTaskProject(ctx, actor, value.ProjectID, permission, required...); err != nil {
			return true, err
		}
		c.Set("automationAnalysis", value)
		return true, nil
	case "GET /api/prefill-tasks/:id":
		value, err := a.Automation.Get(ctx, requestID(c.Param("id")))
		if err != nil {
			return true, err
		}
		if err = a.authorizeTaskProject(ctx, actor, value.ProjectID, iam.ReadFile); err != nil {
			return true, err
		}
		c.Set("automationPrefill", value)
		return true, nil
	case "POST /api/prefill-tasks/:id/cancel", "POST /api/prefill-tasks/:id/retry", "POST /api/prefill-tasks/:id/apply":
		value, err := a.Automation.Get(ctx, requestID(c.Param("id")))
		if err != nil {
			return true, err
		}
		var required []string
		permission := iam.Prefill
		if strings.HasSuffix(route, "/retry") || strings.HasSuffix(route, "/apply") {
			required = []string{iam.ReadFile, iam.EditTranslation}
			if value.Input.InitialPage {
				// This captured task also creates originals, so it needs the original-write right again.
				required = append(required, iam.EditSource)
			}
		}
		if strings.HasSuffix(route, "/apply") {
			permission = iam.EditTranslation
		}
		if err = a.authorizeTaskProject(ctx, actor, value.ProjectID, permission, required...); err != nil {
			return true, err
		}
		c.Set("automationPrefill", value)
		return true, nil
	}
	return false, nil
}

// authorizeEntry decides the entry permission once and derives the admission flags from that same
// capability snapshot; the caller's roles are never read again below.
func (a *API) authorizeEntry(ctx context.Context, actor biz.Actor, scope iam.Scope, entry *automationEntry, route string) error {
	capabilities, err := a.Access.Capability(ctx, actor, scope, iam.Prefill)
	if err != nil {
		return err
	}
	if !slices.Contains(capabilities.Permissions, iam.ReadFile) {
		// Every automation entry reads the page it works on.
		return &biz.Error{Code: biz.CodeForbidden, Message: "Permission denied"}
	}
	switch route {
	case "POST /api/files/:id/analysis", "POST /api/projects/:id/analysis":
		// Recognition writes original text and markers, never a translation.
		if !slices.Contains(capabilities.Permissions, iam.EditSource) {
			return &biz.Error{Code: biz.CodeForbidden, Message: "Permission denied"}
		}
	case "POST /api/files/:id/prefill", "POST /api/projects/:id/prefill":
		// A prefill answers existing lines; discovering new ones additionally needs the source right,
		// which the admitted command checks for itself.
		if !slices.Contains(capabilities.Permissions, iam.EditTranslation) {
			return &biz.Error{Code: biz.CodeForbidden, Message: "Permission denied"}
		}
	}
	entry.Admission = automation.Admission{
		Actor:              actor,
		CanEditSource:      slices.Contains(capabilities.Permissions, iam.EditSource),
		CanEditTranslation: slices.Contains(capabilities.Permissions, iam.EditTranslation),
	}
	return nil
}

// authorizeTaskProject decides once on the chapter that owns an already read task.
func (a *API) authorizeTaskProject(ctx context.Context, actor biz.Actor, projectID int64, permission string, required ...string) error {
	scope, err := a.Access.Resolve(ctx, iam.Resource{Kind: iam.ResourceProject, ID: projectID})
	if err != nil {
		return err
	}
	capabilities, err := a.Access.Capability(ctx, actor, scope, permission)
	if err != nil {
		return err
	}
	for _, permission := range required {
		if !slices.Contains(capabilities.Permissions, permission) {
			return forbidden()
		}
	}
	return nil
}

// startAnalysis admits one page recognition call for the resolved file.
func (a *API) startAnalysis(c *gin.Context) (any, error) {
	in, err := decode[automation.AnalyzeArguments](c)
	if err != nil {
		return nil, err
	}
	if err = requireID(in.FileVersionID); err != nil {
		return nil, err
	}
	entry := c.MustGet("automationEntry").(automationEntry)
	created, err := a.Automation.Analyze(c.Request.Context(), entry.Admission, requestID(c.Param("id")), c.GetHeader("Idempotency-Key"), in)
	if err != nil {
		return nil, err
	}
	return analysisDTO(created), nil
}

func (a *API) startProjectAnalysis(c *gin.Context) (any, error) {
	in, err := decode[automation.AnalyzeProjectArguments](c)
	if err != nil {
		return nil, err
	}
	entry := c.MustGet("automationEntry").(automationEntry)
	ids, err := a.Automation.AnalyzeProject(c.Request.Context(), entry.Admission, entry.ProjectID, c.GetHeader("Idempotency-Key"), in)
	if err != nil {
		return nil, err
	}
	return gin.H{"task_ids": wireIDs(ids)}, nil
}

// readAnalysis publishes the call the entry already read.
func (a *API) readAnalysis(c *gin.Context) (any, error) {
	return analysisDTO(c.MustGet("automationAnalysis").(automation.AnalysisTask)), nil
}

// changeAnalysis retries or cancels one recognition call; the path decides which.
func (a *API) changeAnalysis(c *gin.Context) (any, error) {
	retry := strings.HasSuffix(c.FullPath(), "/retry")
	value, err := a.Automation.ChangeAnalysis(c.Request.Context(), serverActor(c), requestID(c.Param("id")), retry)
	if err != nil {
		return nil, err
	}
	return analysisDTO(value), nil
}

// startPrefill admits one prefill for the resolved chapter, narrowed to the resolved file when the
// caller came through a file path.
func (a *API) startPrefill(c *gin.Context) (any, error) {
	in, err := decode[automation.StartInput](c)
	if err != nil {
		return nil, err
	}
	if err = requireID(in.TargetID); err != nil {
		return nil, err
	}
	entry := c.MustGet("automationEntry").(automationEntry)
	if entry.FileID != nil {
		in.ScopeFileID = entry.FileID
	}
	if in.ScopeFileID != nil {
		if err = requireID(*in.ScopeFileID); err != nil {
			return nil, err
		}
	}
	for _, replacement := range in.Replace {
		if err = requireID(replacement.TranslationID); err != nil {
			return nil, err
		}
		if replacement.ExpectedVersion < 1 {
			return nil, &biz.Error{Code: biz.CodeInvalid, Message: "expected_version required"}
		}
	}
	ids, err := a.Automation.Start(c.Request.Context(), entry.Admission, entry.ProjectID, c.GetHeader("Idempotency-Key"), in)
	if err != nil {
		return nil, err
	}
	return gin.H{"task_ids": wireIDs(ids)}, nil
}

// readPrefill publishes the task the entry already read.
func (a *API) readPrefill(c *gin.Context) (any, error) {
	return prefillDTO(c.MustGet("automationPrefill").(automation.PrefillTask)), nil
}

// changePrefill retries a failed task or cancels one that is still admitted.
func (a *API) changePrefill(c *gin.Context) (any, error) {
	actor := serverActor(c)
	if strings.HasSuffix(c.FullPath(), "/retry") {
		value, err := a.Automation.Retry(c.Request.Context(), actor, requestID(c.Param("id")))
		if err != nil {
			return nil, err
		}
		return prefillDTO(value), nil
	}
	value, err := a.Automation.Cancel(c.Request.Context(), actor, requestID(c.Param("id")))
	if err != nil {
		return nil, err
	}
	return prefillDTO(value), nil
}

// extractProjectTerms runs the public extraction command for the resolved chapter.
func (a *API) extractProjectTerms(c *gin.Context) (any, error) {
	in, err := decode[automation.ExtractTermsArguments](c)
	if err != nil {
		return nil, err
	}
	if err = requireID(in.TargetID); err != nil {
		return nil, err
	}
	entry := c.MustGet("automationEntry").(automationEntry)
	value, err := a.TermExtraction.ExtractTerms(c.Request.Context(), serverActor(c), entry.ProjectID, in)
	if err != nil {
		return nil, err
	}
	return extractionDTO(value), nil
}

func reviewedTaskResult(c *gin.Context) (automation.ModelResult, error) {
	in, err := decode[struct {
		Result *automation.ModelResult `json:"result"`
	}](c)
	if err != nil {
		return automation.ModelResult{}, err
	}
	if in.Result == nil || in.Result.Items == nil {
		return automation.ModelResult{}, invalid("result.items is required")
	}
	return *in.Result, nil
}

func (a *API) applyAnalysis(c *gin.Context) (any, error) {
	result, err := reviewedTaskResult(c)
	if err != nil {
		return nil, err
	}
	value, err := a.Automation.ApplyAnalysis(c.Request.Context(), serverActor(c), requestID(c.Param("id")), result)
	if err != nil {
		return nil, err
	}
	return analysisDTO(value), nil
}

func (a *API) applyPrefill(c *gin.Context) (any, error) {
	result, err := reviewedTaskResult(c)
	if err != nil {
		return nil, err
	}
	value, err := a.Automation.Apply(c.Request.Context(), serverActor(c), requestID(c.Param("id")), result)
	if err != nil {
		return nil, err
	}
	return prefillDTO(value), nil
}

func (a *API) applyProjectTerms(c *gin.Context) (any, error) {
	in, err := decode[struct {
		BaseID int64                     `json:"base_id,string"`
		Terms  []automation.ProposedTerm `json:"terms"`
	}](c)
	if err != nil {
		return nil, err
	}
	if err = requireID(in.BaseID); err != nil {
		return nil, err
	}
	if in.Terms == nil {
		return nil, invalid("terms is required")
	}
	entry := c.MustGet("automationEntry").(automationEntry)
	value, err := a.TermExtraction.ApplyTerms(c.Request.Context(), serverActor(c), entry.ProjectID, in.BaseID, in.Terms)
	if err != nil {
		return nil, err
	}
	return extractionDTO(value), nil
}
