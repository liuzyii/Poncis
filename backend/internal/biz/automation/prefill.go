package automation

import (
	"context"
	"errors"
	"log/slog"
	"strings"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/editing"
	"poncis/backend/internal/biz/tasks"
)

// Start admits translation of saved originals. Only task identity is persisted;
// model input is read from current business data when execution starts.
func (s *Service) Start(ctx context.Context, admission Admission, projectID int64, in StartInput) ([]int64, error) {
	if s.generator == nil {
		return nil, &biz.Error{Code: biz.CodeUnavailable, Message: "Translation model is not configured"}
	}
	ids := []int64{}
	drafts := []tasks.Draft{}
	err := s.repository.Within(ctx, func(w Writer) error {
		archived, err := w.LockProject(ctx, projectID)
		if err != nil {
			return err
		}
		if archived {
			return &biz.Error{Code: biz.CodeConflict, Message: "Project is archived"}
		}
		pages, err := w.Pages(ctx, projectID, in.ScopePageID)
		if err != nil {
			return err
		}
		var states map[int64]editing.PageState
		if in.ScopePageID == nil {
			states, err = lockBatchPages(ctx, w, pages)
			if err != nil {
				return err
			}
		}
		for _, page := range pages {
			state := states[page.ID]
			if in.ScopePageID != nil {
				state, err = w.LockPage(ctx, *in.ScopePageID)
				if err != nil {
					return err
				}
			}
			if err := state.Writable(); err != nil {
				return err
			}
			sources, err := w.LiveSources(ctx, state.Page.ID)
			if err != nil {
				return err
			}
			eligible := false
			for _, source := range sources {
				if source.Requirement == "separator" || strings.TrimSpace(source.Raw) == "" {
					continue
				}
				if !admission.CanEditTranslation {
					// An existing original line is answered through its shared current translation.
					continue
				}
				eligible = true
				break
			}
			if !eligible {
				continue
			}
			drafts = append(drafts, tasks.Draft{ProjectID: projectID, PageID: page.ID})
		}
		if len(drafts) == 0 {
			return nil
		}
		request := tasks.Admission{Kind: tasks.KindPrefill, Scope: "project", ProjectID: projectID,
			ActorID: admission.Actor.ID, Drafts: drafts}
		if in.ScopePageID != nil {
			request.Scope, request.PageID = "page", *in.ScopePageID
		}
		_, receipts, err := w.Admit(ctx, request)
		if err != nil {
			return err
		}
		ids = taskIDs(receipts)
		if err := w.EnqueueTaskBatch(ctx, ids); err != nil {
			return err
		}
		return w.Notify(ctx, projectID, ids[0], tasks.KindPrefill)
	})
	if err != nil {
		return nil, err
	}
	slog.InfoContext(ctx, "Prefill admitted", "project_id", projectID, "task_count", len(ids))
	return ids, nil
}

// ExecutePrefill reads current saved input and returns its result in memory only.
// A duplicate queue delivery never calls the model or recreates a previous result.
func (s *Service) ExecutePrefill(ctx context.Context, id int64) (PrefillTask, error) {
	out, err := executePage(ctx, s.repository, id, tasks.KindPrefill, prefillExecution{s}, s.results.Prefill)
	if err != nil {
		return PrefillTask{}, err
	}
	if out.completed {
		slog.InfoContext(ctx, "Prefill completed", "task_id", id, "filled_count", len(out.answer.result.Items))
	}
	return out.task, nil
}

type prefillExecution struct{ *Service }

func (e prefillExecution) Claim(ctx context.Context, id int64) (PrefillTask, bool, error) {
	value, claimed, err := e.repository.ClaimTask(ctx, id)
	if err == nil && claimed {
		slog.InfoContext(ctx, "Prefill started", "task_id", id)
	}
	return value, claimed, err
}
func (e prefillExecution) Read(ctx context.Context, id int64) (PrefillTask, error) {
	return e.repository.Task(ctx, id)
}
func (e prefillExecution) Fail(ctx context.Context, expected tasks.Metadata) (bool, error) {
	return e.repository.FailTask(ctx, expected)
}
func (e prefillExecution) Capture(ctx context.Context, w Writer, call PrefillTask) (PrefillTask, error) {
	current, err := w.LockTask(ctx, call.ID)
	if err != nil {
		return PrefillTask{}, err
	}
	if current.Status != tasks.StatusRunning {
		return current, nil
	}
	if e.generator == nil {
		return PrefillTask{}, &phaseFailure{phase: "model_unavailable", cause: &biz.Error{Code: biz.CodeUnavailable, Message: "Translation model is not configured"}}
	}
	current.Input, err = loadPrefillInput(ctx, w, current)
	return current, err
}
func (e prefillExecution) Infer(ctx context.Context, call PrefillTask) (pageAnswer, error) {
	slog.InfoContext(ctx, "Prefill input loaded", "task_id", call.ID, "source_count", len(call.Input.Sources))
	var image []byte
	var contentType string
	var err error
	if call.Input.AssetID != 0 {
		image, contentType, err = e.loadTaskImage(ctx, call)
		if err != nil {
			return pageAnswer{}, &phaseFailure{phase: "image_unavailable", cause: err}
		}
	}
	result, metadata, err := e.generator.GenerateTranslations(ctx, modelInput(call.Input, image, contentType))
	if err != nil {
		phase := "model_failed"
		if errors.Is(err, ErrInvalidModelOutput) {
			phase = "invalid_model_output"
		}
		return pageAnswer{}, &phaseFailure{phase: phase, cause: err, metadata: &metadata}
	}
	result, repairs := repairTranslationResult(call.Input, result)
	if repairs.Any() {
		slog.InfoContext(ctx, "Prefill repair", "task_id", call.ID, "dropped_unknown", repairs.DroppedUnknown,
			"dropped_duplicate", repairs.DroppedDuplicate, "dropped_blank", repairs.DroppedBlank,
			"stripped_fields", repairs.StrippedFields, "regenerated_keys", repairs.RegeneratedKeys)
	}
	slog.InfoContext(ctx, "Prefill inference completed", "task_id", call.ID, "model", metadata.Model, "prompt_version", metadata.PromptVersion, "request_id", metadata.RequestID, "item_count", len(result.Items))
	if err = validateResult(call.Input, result); err != nil {
		return pageAnswer{}, &phaseFailure{phase: "invalid_model_output", cause: err, metadata: &metadata}
	}
	return pageAnswer{result: result, metadata: metadata, imageBytes: len(image)}, nil
}
func (e prefillExecution) Complete(ctx context.Context, w Writer, call PrefillTask, result ModelResult) (PrefillTask, bool, error) {
	current, err := w.LockTask(ctx, call.ID)
	if err != nil {
		return PrefillTask{}, false, err
	}
	if current.Status != tasks.StatusRunning || !current.Metadata().SameIdentity(call.Metadata()) {
		return current, false, nil
	}
	if err = compatiblePage(ctx, w, current.ProjectID, call.Input); err != nil {
		return PrefillTask{}, false, err
	}
	saved, err := w.CompleteTask(ctx, current)
	if err != nil {
		return PrefillTask{}, false, err
	}
	completed := saved.Status == tasks.StatusSucceeded
	if completed {
		saved.Input = call.Input
		saved.Result = &result
	}
	return saved, completed, nil
}

// loadPrefillInput captures a consistent, typed execution input under the page lock.
// The captured text, context and version baselines never enter the task record.
func loadPrefillInput(ctx context.Context, w Writer, task PrefillTask) (Input, error) {
	pair, err := w.LanguagePair(ctx, task.ProjectID)
	if err != nil {
		return Input{}, err
	}
	state, err := w.LockPage(ctx, task.PageID)
	if err != nil {
		return Input{}, err
	}
	if err = state.Writable(); err != nil {
		return Input{}, err
	}
	if state.Page.ProjectID != task.ProjectID {
		return Input{}, &biz.Error{Code: biz.CodeConflict, Message: "Page has no original text"}
	}
	sources, err := w.LiveSources(ctx, state.Page.ID)
	if err != nil {
		return Input{}, err
	}
	selected := make([]SourceInput, 0, len(sources))
	for _, source := range sources {
		if source.Requirement == "separator" || strings.TrimSpace(source.Raw) == "" {
			continue
		}
		// The page read already mounts each line's newest saved translation, so the captured
		// baseline needs no second read per entry.
		var current *CurrentText
		if source.Translation != nil {
			current = &CurrentText{ID: source.Translation.ID, Content: source.Translation.Content}
		}
		source.X, source.Y = editing.RoundSourceCoordinatePointer(source.X), editing.RoundSourceCoordinatePointer(source.Y)
		selected = append(selected, SourceInput{Source: source, Current: current})
	}
	if len(selected) == 0 {
		return Input{}, &biz.Error{Code: biz.CodeConflict, Message: "Page has no original text"}
	}
	context, references, err := w.CaptureContext(ctx, task.ProjectID, state.Page.ID)
	if err != nil {
		return Input{}, err
	}
	context = boundContext(context)
	terms, truncated := boundTerms(references)
	context.GlossaryTruncated = truncated
	input := Input{
		PageID:         state.Page.ID,
		SourceLanguage: pair.Source, TargetLanguage: pair.Target, Sources: selected, Terms: terms, Context: &context,
	}
	if state.Page.AssetID != nil {
		input.AssetID = *state.Page.AssetID
	}
	return input, nil
}

// compatiblePage re-checks the page an admitted prefill still works on.
func compatiblePage(ctx context.Context, w Writer, projectID int64, input Input) error {
	pair, err := w.LanguagePair(ctx, projectID)
	if err != nil {
		return err
	}
	if !strings.EqualFold(pair.Source, input.SourceLanguage) || !strings.EqualFold(pair.Target, input.TargetLanguage) {
		return &biz.Error{Code: biz.CodeConflict, Message: "Language pair changed"}
	}
	state, err := w.LockPage(ctx, input.PageID)
	if err != nil {
		return err
	}
	assetID := int64(0)
	if state.Page.AssetID != nil {
		assetID = *state.Page.AssetID
	}
	if assetID != input.AssetID {
		return &biz.Error{Code: biz.CodeConflict, Message: "Page image changed"}
	}
	if err := state.Writable(); err != nil {
		return err
	}
	return nil
}
