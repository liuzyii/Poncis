package api

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/automation"
	"poncis/backend/internal/biz/iam"
	"poncis/backend/internal/biz/tasks"
)

// automationEntry binds the server-resolved chapter and admission once at the HTTP boundary.
type automationEntry struct {
	ProjectID int64
	PageID    *int64
	Admission automation.Admission
}

type pageTaskResponse struct {
	taskResponseMeta
	PageID          int64                   `json:"page_id,string"`
	InitiatedBy     int64                   `json:"initiated_by,string"`
	Result          *automation.ModelResult `json:"result"`
	CapturedSources []sourceResponse        `json:"captured_sources"`
}

type capturedTranslationResponse struct {
	ID      int64  `json:"id,string"`
	Content string `json:"content"`
}

type prefillResponse struct {
	pageTaskResponse
	CapturedTranslations map[string]*capturedTranslationResponse `json:"captured_translations"`
}

type extractionConflictResponse struct {
	Source      string `json:"source"`
	Existing    string `json:"existing"`
	Proposed    string `json:"proposed"`
	Unconfirmed bool   `json:"unconfirmed,omitempty"`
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
}

func (a *API) registerAutomation(g *gin.RouterGroup) {
	g.POST("/pages/:id/analysis", a.respond(200, a.authorizeAutomationEntry(iam.ResourcePage, iam.Prefill, iam.EditSource), a.startAnalysis))
	g.POST("/projects/:id/analysis", a.respond(202, a.authorizeAutomationEntry(iam.ResourceProject, iam.Prefill, iam.EditSource), a.startProjectAnalysis))
	g.GET("/analysis-tasks/:id", a.respond(200, authorizeTask(a, a.Automation.GetAnalysis, iam.ReadPage), a.readAnalysis))
	g.POST("/analysis-tasks/:id/cancel", a.respond(200, authorizeTask(a, a.Automation.GetAnalysis, iam.Prefill, iam.ReadPage), a.changeAnalysis(false)))
	g.POST("/analysis-tasks/:id/retry", a.respond(202, authorizeTask(a, a.Automation.GetAnalysis, iam.Prefill, iam.ReadPage, iam.EditSource), a.changeAnalysis(true)))
	g.POST("/pages/:id/prefill", a.respond(200, a.authorizeAutomationEntry(iam.ResourcePage, iam.Prefill, iam.EditTranslation), a.startPrefill))
	g.POST("/projects/:id/prefill", a.respond(202, a.authorizeAutomationEntry(iam.ResourceProject, iam.Prefill, iam.EditTranslation), a.startPrefill))
	g.GET("/prefill-tasks/:id", a.respond(200, authorizeTask(a, a.Automation.Get, iam.ReadPage), a.readPrefill))
	g.POST("/prefill-tasks/:id/cancel", a.respond(200, authorizeTask(a, a.Automation.Get, iam.Prefill, iam.ReadPage), a.changePrefill(false)))
	g.POST("/prefill-tasks/:id/retry", a.respond(202, authorizeTask(a, a.Automation.Get, iam.Prefill, iam.ReadPage, iam.EditTranslation), a.changePrefill(true)))
	g.POST("/projects/:id/extract-terms", a.respond(202, a.authorizeAutomationEntry(iam.ResourceProject, iam.ManageProject, ""), a.extractProjectTerms))
	g.POST("/projects/:id/extracted-terms/apply", a.respond(200, a.authorizeAutomationEntry(iam.ResourceProject, iam.ManageProject, ""), a.applyProjectTerms))
}

// analysisDTO exposes the review result and the execution-time source baseline without private model
// input. The page identity comes from the durable task; captured lines come from the in-memory
// snapshot, so a delivered result always carries the exact baseline it was produced against.
func analysisDTO(value automation.AnalysisTask) pageTaskResponse {
	return pageTaskResponse{
		taskResponseMeta: publicTaskMeta(value.Metadata()),
		PageID:           value.PageID,
		InitiatedBy:      value.InitiatedBy,
		Result:           value.Result,
		CapturedSources:  mapItems(value.Snapshot.Sources, sourceDTO),
	}
}

// prefillDTO exposes review baselines without the private model input or request metadata.
func prefillDTO(value automation.PrefillTask) prefillResponse {
	out := prefillResponse{
		pageTaskResponse: pageTaskResponse{
			taskResponseMeta: publicTaskMeta(value.Metadata()), PageID: value.PageID,
			InitiatedBy: value.InitiatedBy, Result: value.Result, CapturedSources: []sourceResponse{},
		},
		CapturedTranslations: map[string]*capturedTranslationResponse{},
	}
	for _, source := range value.Input.Sources {
		out.CapturedSources = append(out.CapturedSources, sourceDTO(source.Source))
		var current *capturedTranslationResponse
		if source.Current != nil {
			current = &capturedTranslationResponse{ID: source.Current.ID, Content: source.Current.Content}
		}
		out.CapturedTranslations[strconv.FormatInt(source.Source.ID, 10)] = current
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
		Conflicts: []extractionConflictResponse{},
	}
	if out.Proposals == nil {
		out.Proposals = []automation.ProposedTerm{}
	}
	out.Added.Count = value.Added.Count
	out.Added.Terms = mapItems(value.Added.Terms, termView)
	unconfirmed := make(map[string]bool, len(value.UnconfirmedSources))
	for _, source := range value.UnconfirmedSources {
		unconfirmed[source] = true
	}
	for _, conflict := range value.Conflicts {
		out.Conflicts = append(out.Conflicts, extractionConflictResponse{Source: conflict.Source, Existing: conflict.Existing, Proposed: conflict.Proposed, Unconfirmed: unconfirmed[conflict.Source]})
	}
	return out
}

// authorizeAutomationEntry fixes the owning project and admission from one capability snapshot.
func (a *API) authorizeAutomationEntry(kind iam.ResourceKind, permission, edit string) authorization {
	required := []string{iam.ReadPage}
	if edit != "" {
		required = append(required, edit)
	}
	authorize := a.requirePermission(kind, permission, required...)
	return func(c *gin.Context) error {
		if err := authorize(c); err != nil {
			return err
		}
		capabilities := authorizedScope(c).Capabilities
		actor := serverActor(c)
		entry := automationEntry{ProjectID: authorizedScope(c).Scope.ID, Admission: automation.Admission{
			Actor:              actor,
			CanEditSource:      slices.Contains(capabilities.Permissions, iam.EditSource),
			CanEditTranslation: slices.Contains(capabilities.Permissions, iam.EditTranslation),
		}}
		if kind == iam.ResourcePage {
			id := requestID(c.Param("id"))
			entry.PageID = &id
		}
		c.Set("automationEntry", entry)
		return nil
	}
}

// authorizeTask reads one concrete task and binds it only after checking its actual project.
func authorizeTask[T tasks.Task](a *API, read func(context.Context, int64) (T, error), permission string, required ...string) authorization {
	return func(c *gin.Context) error {
		ctx := c.Request.Context()
		value, err := read(ctx, requestID(c.Param("id")))
		if err != nil {
			return err
		}
		scope, err := a.Access.Resolve(ctx, iam.Resource{Kind: iam.ResourceProject, ID: value.Metadata().ProjectID})
		if err != nil {
			return err
		}
		if err = a.authorizeScope(c, scope, permission, required...); err != nil {
			return err
		}
		c.Set("automationTask", value)
		return nil
	}
}

// startAnalysis admits one page recognition call for the resolved file.
func (a *API) startAnalysis(c *gin.Context) (any, error) {
	in, err := decode[automation.AnalyzeArguments](c)
	if err != nil {
		return nil, err
	}
	if err = requireID(in.PageID); err != nil {
		return nil, err
	}
	if in.PageID != requestID(c.Param("id")) {
		return nil, invalid("page_id does not match the requested page")
	}
	entry := c.MustGet("automationEntry").(automationEntry)
	created, err := a.Automation.Analyze(c.Request.Context(), entry.Admission, in.PageID, in)
	if err != nil {
		return nil, err
	}
	value, err := a.waitAnalysis(c.Request.Context(), created.ID)
	if err != nil {
		return nil, err
	}
	return analysisDTO(value), nil
}

func (a *API) startProjectAnalysis(c *gin.Context) (any, error) {
	in, err := decode[automation.AnalyzeProjectArguments](c)
	if err != nil {
		return nil, err
	}
	entry := c.MustGet("automationEntry").(automationEntry)
	ids, err := a.Automation.AnalyzeProject(c.Request.Context(), entry.Admission, entry.ProjectID, in)
	if err != nil {
		return nil, err
	}
	return gin.H{"task_ids": wireIDs(ids)}, nil
}

// readAnalysis supplements the committed receipt with a still-available in-memory result. A batch page
// result is not durable; only its owner sees it during the short Redis delivery lifetime.
func (a *API) readAnalysis(c *gin.Context) (any, error) {
	value := c.MustGet("automationTask").(automation.AnalysisTask)
	value.Snapshot, value.Result = automation.AnalysisSnapshot{}, nil
	if value.Status == tasks.StatusSucceeded && value.InitiatedBy == actor(c).ID && a.AnalysisResults != nil {
		result, ok, err := a.AnalysisResults.Result(c.Request.Context(), value.Metadata())
		if err != nil {
			return nil, resultUnavailable()
		}
		if ok {
			value.Snapshot, value.Result = result.Snapshot, result.Result
		}
	}
	return analysisDTO(value), nil
}

// changeAnalysis binds one recognition action at registration. The original
// receipt's scope decides whether HTTP waits for the result; every retry is queued like its original
// admission. Reading the old scope avoids trusting a retry row before its group is recorded.
func (a *API) changeAnalysis(retry bool) endpoint {
	return func(c *gin.Context) (any, error) {
		value, err := a.Automation.ChangeAnalysis(c.Request.Context(), serverActor(c), requestID(c.Param("id")), retry)
		if err != nil {
			return nil, err
		}
		scope := c.MustGet("automationTask").(automation.AnalysisTask).Scope
		if retry && scope == "page" {
			value, err = a.waitAnalysis(c.Request.Context(), value.ID)
			if err != nil {
				return nil, err
			}
		}
		return analysisDTO(value), nil
	}
}

// startPrefill admits one prefill for the resolved chapter, narrowed to the resolved file when the
// caller came through a file path.
func (a *API) startPrefill(c *gin.Context) (any, error) {
	in, err := decode[automation.StartInput](c)
	if err != nil {
		return nil, err
	}
	entry := c.MustGet("automationEntry").(automationEntry)
	if entry.PageID != nil {
		if in.ScopePageID != nil && *in.ScopePageID != *entry.PageID {
			return nil, invalid("scope_page_id does not match the requested page")
		}
		in.ScopePageID = entry.PageID
	}
	if in.ScopePageID != nil {
		if err = requireID(*in.ScopePageID); err != nil {
			return nil, err
		}
	}
	ids, err := a.Automation.Start(c.Request.Context(), entry.Admission, entry.ProjectID, in)
	if err != nil {
		return nil, err
	}
	if in.ScopePageID != nil && len(ids) == 1 {
		value, err := a.waitPrefill(c.Request.Context(), ids[0])
		if err != nil {
			return nil, err
		}
		return prefillDTO(value), nil
	}
	return gin.H{"task_ids": wireIDs(ids)}, nil
}

// readPrefill supplements committed metadata with a still-available in-memory result.
func (a *API) readPrefill(c *gin.Context) (any, error) {
	value := c.MustGet("automationTask").(automation.PrefillTask)
	value.Input, value.Result = automation.Input{}, nil
	if value.Status == tasks.StatusSucceeded && value.InitiatedBy == actor(c).ID && a.PrefillResults != nil {
		result, ok, err := a.PrefillResults.Result(c.Request.Context(), value.Metadata())
		if err != nil {
			return nil, resultUnavailable()
		}
		if ok {
			value.Input, value.Result = result.Input, result.Result
		}
	}
	return prefillDTO(value), nil
}

// changePrefill retries a failed task or cancels one that is still admitted.
func (a *API) changePrefill(retry bool) endpoint {
	return func(c *gin.Context) (any, error) {
		change := a.Automation.Cancel
		if retry {
			change = a.Automation.Retry
		}
		value, err := change(c.Request.Context(), serverActor(c), requestID(c.Param("id")))
		if err != nil {
			return nil, err
		}
		if retry && value.Scope == "page" {
			value, err = a.waitPrefill(c.Request.Context(), value.ID)
			if err != nil {
				return nil, err
			}
		}
		return prefillDTO(value), nil
	}
}

// extractProjectTerms runs the public extraction command for the resolved chapter.
func (a *API) extractProjectTerms(c *gin.Context) (any, error) {
	if _, err := decode[struct{}](c); err != nil {
		return nil, err
	}
	entry := c.MustGet("automationEntry").(automationEntry)
	details, err := a.Projects.Chapter(c.Request.Context(), entry.ProjectID)
	if err != nil {
		return nil, err
	}
	value, err := a.TermTasks.Start(c.Request.Context(), serverActor(c), details.Work.ID, []automation.TermTaskProject{{ID: entry.ProjectID, Name: details.Chapter.Name}})
	if err != nil {
		return nil, err
	}
	return gin.H{"group_id": strconv.FormatInt(value, 10)}, nil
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

// A page request waits briefly, then returns its real receipt. Slow inference or
// queueing continues in the engine; subsequent typed reads recover its result.
const inlineTaskWait = 5 * time.Second

func waitTask[T tasks.Task](ctx context.Context, read func(context.Context) (T, error)) (T, error) {
	wait, cancel := context.WithTimeout(ctx, inlineTaskWait)
	defer cancel()
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	var latest T
	seen := false
	for {
		value, err := read(wait)
		if ctx.Err() != nil {
			return latest, ctx.Err()
		}
		if err != nil {
			if seen && wait.Err() == context.DeadlineExceeded && errors.Is(err, context.DeadlineExceeded) {
				return latest, nil
			}
			return value, err
		}
		status := value.Metadata().Status
		if status != tasks.StatusQueued && status != tasks.StatusRunning {
			return value, err
		}
		latest, seen = value, true
		select {
		case <-wait.Done():
			return latest, ctx.Err()
		case <-ticker.C:
		}
	}
}
func resultUnavailable() error {
	return &biz.Error{Code: biz.CodeUnavailable, Message: "Task result service unavailable"}
}
func (a *API) waitAnalysis(ctx context.Context, id int64) (automation.AnalysisTask, error) {
	value, err := waitTask(ctx, func(ctx context.Context) (automation.AnalysisTask, error) { return a.Automation.GetAnalysis(ctx, id) })
	if err != nil || value.Status != tasks.StatusSucceeded {
		return value, err
	}
	if a.AnalysisResults == nil {
		return value, resultUnavailable()
	}
	result, ok, err := a.AnalysisResults.Result(ctx, value.Metadata())
	if err != nil || !ok {
		return value, resultUnavailable()
	}
	value.Result, value.Snapshot = result.Result, result.Snapshot
	return value, nil
}
func (a *API) waitPrefill(ctx context.Context, id int64) (automation.PrefillTask, error) {
	value, err := waitTask(ctx, func(ctx context.Context) (automation.PrefillTask, error) { return a.Automation.Get(ctx, id) })
	if err != nil || value.Status != tasks.StatusSucceeded {
		return value, err
	}
	if a.PrefillResults == nil {
		return value, resultUnavailable()
	}
	result, ok, err := a.PrefillResults.Result(ctx, value.Metadata())
	if err != nil || !ok {
		return value, resultUnavailable()
	}
	value.Result, value.Input = result.Result, result.Input
	return value, nil
}
