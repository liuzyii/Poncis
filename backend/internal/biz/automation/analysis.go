package automation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/editing"
	"poncis/backend/internal/biz/tasks"
)

// Analyze admits one page recognition call. Admission records only the page and the operation; the
// current saved page is read again when execution starts, so a queued call never replays old content.
func (s *Service) Analyze(ctx context.Context, admission Admission, fileID int64, in AnalyzeArguments) (AnalysisTask, error) {
	if err := s.validateAnalysisAdmission(admission, in.Mode); err != nil {
		return AnalysisTask{}, err
	}
	in.Mode = "text"
	if in.PageID <= 0 {
		return AnalysisTask{}, &biz.Error{Code: biz.CodeInvalid, Message: "Invalid analysis arguments"}
	}
	node, err := s.repository.Page(ctx, fileID)
	if err != nil {
		return AnalysisTask{}, err
	}
	var taskID int64
	err = s.repository.Within(ctx, func(w Writer) error {
		state, err := w.LockPage(ctx, in.PageID)
		if err != nil {
			return err
		}
		if state.Page.ID != fileID || state.Page.ProjectID != node.ProjectID {
			return &biz.Error{Code: biz.CodeNotFound, Message: "Resource not found"}
		}
		if err := validateAnalysisPage(state); err != nil {
			return err
		}
		_, receipts, err := w.Admit(ctx, tasks.Admission{Kind: tasks.KindAnalysis, Scope: "page",
			ProjectID: node.ProjectID, PageID: fileID, ActorID: admission.Actor.ID,
			Drafts: []tasks.Draft{{ProjectID: node.ProjectID, PageID: fileID}}})
		if err != nil {
			return err
		}
		taskID = receipts[0].ID
		return w.EnqueueTask(ctx, taskID)
	})
	if err != nil {
		return AnalysisTask{}, err
	}
	return s.repository.Analysis(ctx, taskID)
}

func (s *Service) validateAnalysisAdmission(admission Admission, mode string) error {
	if s.analyzer == nil || s.store == nil {
		return &biz.Error{Code: biz.CodeUnavailable, Message: "Page analysis model is not configured"}
	}
	switch mode {
	case "", "text":
	default:
		return &biz.Error{Code: biz.CodeInvalid, Message: "Invalid analysis mode"}
	}
	if !admission.CanEditSource {
		return &biz.Error{Code: biz.CodeForbidden, Message: "Permission denied"}
	}
	return nil
}

func validateAnalysisPage(state editing.PageState) error {
	if state.Page.Kind != "image" {
		return &biz.Error{Code: biz.CodeInvalid, Message: "Page recognition requires an image"}
	}
	if err := state.Writable(); err != nil {
		return err
	}
	if state.Page.AssetID == nil {
		return &biz.Error{Code: biz.CodeInvalid, Message: "Page has no readable image"}
	}
	return nil
}

// ChangeAnalysis records a retry or a cancellation of one analysis call.
func (s *Service) ChangeAnalysis(ctx context.Context, actor biz.Actor, id int64, retry bool) (AnalysisTask, error) {
	if retry {
		ids, _, err := s.RetryAnalysisBatch(ctx, actor, []int64{id}, tasks.Admission{})
		if err != nil {
			return AnalysisTask{}, err
		}
		return s.repository.Analysis(ctx, ids[0])
	}
	var value AnalysisTask
	err := s.repository.Within(ctx, func(w Writer) error {
		current, err := w.LockAnalysis(ctx, id)
		if err != nil {
			return err
		}
		if err = current.Base.CheckCancel(actor); err != nil {
			return err
		}
		value, err = w.CancelAnalysis(ctx, current)
		return err
	})
	if err != nil {
		return AnalysisTask{}, err
	}
	return value, nil
}

// ExecuteAnalysis returns the result directly to its caller. Ephemeral page output exists only in
// the request's working memory; the repository stores the terminal state, not the model exchange.
func (s *Service) ExecuteAnalysis(ctx context.Context, id int64) (AnalysisTask, error) {
	out, err := executePage(ctx, s.repository, id, tasks.KindAnalysis, analysisExecution{s}, s.results.Analysis)
	if err != nil {
		return AnalysisTask{}, err
	}
	if out.completed {
		newCount, unreadCount := 0, 0
		for _, item := range out.answer.result.Items {
			if item.SourceID == nil {
				newCount++
			}
			if strings.TrimSpace(deref(item.Content)) == "" {
				unreadCount++
			}
		}
		metadata := out.answer.metadata
		slog.InfoContext(ctx, "analysis completed", "task_id", out.task.ID, "mode", out.task.Mode, "model", metadata.Model, "request_id", metadata.RequestID, "prompt_version", metadata.PromptVersion, "attempts", metadata.Attempts, "captured_count", len(out.task.Snapshot.Sources), "items", len(out.answer.result.Items), "new_count", newCount, "unread_count", unreadCount, "image_bytes", out.answer.imageBytes)
	}
	return out.task, nil
}

type analysisExecution struct{ *Service }

func (e analysisExecution) Claim(ctx context.Context, id int64) (AnalysisTask, bool, error) {
	return e.repository.ClaimAnalysis(ctx, id)
}
func (e analysisExecution) Read(ctx context.Context, id int64) (AnalysisTask, error) {
	return e.repository.Analysis(ctx, id)
}
func (e analysisExecution) Fail(ctx context.Context, expected tasks.Metadata) (bool, error) {
	return e.repository.FailAnalysis(ctx, expected)
}
func (e analysisExecution) Capture(ctx context.Context, w Writer, call AnalysisTask) (AnalysisTask, error) {
	current, err := w.LockAnalysis(ctx, call.ID)
	if err != nil {
		return AnalysisTask{}, err
	}
	if current.Status != tasks.StatusRunning {
		return current, nil
	}
	if e.analyzer == nil || e.store == nil {
		return AnalysisTask{}, &phaseFailure{phase: "model_unavailable", cause: &biz.Error{Code: biz.CodeUnavailable, Message: "Page analysis model is not configured"}}
	}
	current.Mode = "text"
	current.Snapshot, err = captureCurrentAnalysis(ctx, w, current)
	return current, err
}
func (e analysisExecution) Infer(ctx context.Context, call AnalysisTask) (pageAnswer, error) {
	image, contentType, err := e.loadAnalysisImage(ctx, call)
	if err != nil {
		return pageAnswer{}, &phaseFailure{phase: "image_unavailable", cause: err}
	}
	input := PageAnalysisInput{Image: image, ContentType: contentType, SourceLanguage: call.Snapshot.SourceLanguage, Sources: providerSources(call.Snapshot.Sources), InitialPage: call.Snapshot.InitialPage, Mode: call.Mode}
	for attempt := 1; ; attempt++ {
		raw, metadata, err := e.analyzer.AnalyzePage(ctx, input)
		metadata.Attempts = attempt
		err = safeAnalysisProtocolError(err)
		var result ModelResult
		if err == nil {
			result, err = prepareRepairedAnalysisResult(call, raw)
		}
		if err == nil {
			return pageAnswer{result: result, metadata: metadata, imageBytes: len(image)}, nil
		}
		phase := "model_failed"
		if errors.Is(err, ErrInvalidModelOutput) {
			phase = "invalid_model_output"
			input.Correction = "The previous response did not meet the output contract. Read the same image again and return the complete page in the required schema, including every saved source and every discovered text block."
		}
		var validation *ValidationError
		attributes := []any{"task_id", call.ID, "attempt", attempt, "phase_code", phase, "error", err, "model", metadata.Model, "prompt_version", metadata.PromptVersion, "request_id", metadata.RequestID, "usage", string(metadata.Usage)}
		if errors.As(err, &validation) {
			reference := "discovered entry"
			if validation.SourceID > 0 {
				reference = fmt.Sprintf("source_id=%d", validation.SourceID)
			}
			input.Correction = fmt.Sprintf("%s: %s; %s. Read the same image again and return the complete corrected page, retaining every saved source and every discovered text block.", validation.Strategy, reference, validation.Message)
			attributes = append(attributes, "validation_strategy", validation.Strategy, "source_id", validation.SourceID)
		}
		var retryable *RetryableModelError
		retry := attempt < 3 && ctx.Err() == nil && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) && (errors.Is(err, ErrInvalidModelOutput) || errors.As(err, &retryable))
		stillRunning := func() bool {
			// A cancellation or a newer task generation must stop additional paid inference.
			current, readErr := e.repository.Analysis(ctx, call.ID)
			return readErr == nil && current.Status == tasks.StatusRunning && current.Metadata().SameIdentity(call.Metadata())
		}
		if retry {
			retry = stillRunning()
		}
		var delay time.Duration
		if retry && retryable != nil {
			delay = time.Duration(attempt) * 500 * time.Millisecond
			attributes = append(attributes, "retry_delay_ms", delay.Milliseconds())
		}
		slog.WarnContext(ctx, "analysis attempt failed", append(attributes, "retrying", retry)...)
		if !retry {
			return pageAnswer{}, &phaseFailure{phase: phase, cause: err, metadata: &metadata}
		}
		if delay > 0 {
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return pageAnswer{}, &phaseFailure{phase: phase, cause: ctx.Err(), metadata: &metadata}
			case <-timer.C:
			}
			if ctx.Err() != nil {
				return pageAnswer{}, &phaseFailure{phase: phase, cause: ctx.Err(), metadata: &metadata}
			}
			if !stillRunning() {
				return pageAnswer{}, &phaseFailure{phase: phase, cause: err, metadata: &metadata}
			}
		}
	}
}

// JSON errors can quote model-supplied field names or values. Keep their useful
// diagnostic category without carrying response text into logs or correction input.
func safeAnalysisProtocolError(err error) error {
	if errors.Is(err, context.Canceled) {
		return context.Canceled
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return context.DeadlineExceeded
	}
	if !errors.Is(err, ErrInvalidModelOutput) {
		return err
	}
	var validation *ValidationError
	if errors.As(err, &validation) {
		return err
	}
	var syntax *json.SyntaxError
	var fieldType *json.UnmarshalTypeError
	detail := "response did not match the required output contract"
	switch {
	case errors.As(err, &syntax):
		detail = fmt.Sprintf("invalid JSON syntax at byte %d", syntax.Offset)
	case errors.As(err, &fieldType):
		detail = "invalid JSON field type"
	case strings.Contains(err.Error(), "unknown field"):
		detail = "unexpected JSON field"
	case strings.Contains(err.Error(), "requires an items array"):
		detail = "missing items array"
	case strings.Contains(err.Error(), "source reference"), strings.Contains(err.Error(), "canonical positive source ID"):
		detail = "invalid source reference"
	case strings.Contains(err.Error(), "trailing data"):
		detail = "unexpected trailing data"
	}
	return fmt.Errorf("%w: %s", ErrInvalidModelOutput, detail)
}
func (e analysisExecution) Complete(ctx context.Context, w Writer, call AnalysisTask, result ModelResult) (AnalysisTask, bool, error) {
	current, err := w.LockAnalysis(ctx, call.ID)
	if err != nil {
		return AnalysisTask{}, false, err
	}
	if current.Status != tasks.StatusRunning || !current.Metadata().SameIdentity(call.Metadata()) {
		return current, false, nil
	}
	if err = checkAnalysisPage(ctx, w, call); err != nil {
		return AnalysisTask{}, false, err
	}
	saved, err := w.CompleteAnalysis(ctx, current)
	if err != nil {
		return AnalysisTask{}, false, err
	}
	completed := saved.Status == tasks.StatusSucceeded
	if completed {
		saved.Result = &result
		saved.Snapshot = call.Snapshot
		saved.Mode, saved.Scope = call.Mode, call.Scope
	}
	return saved, completed, nil
}

// captureCurrentAnalysis reads the page's current saved point set under the execution transaction.
// Already saved text never suppresses recognition: the model still sees the complete point set.
func captureCurrentAnalysis(ctx context.Context, w Writer, call AnalysisTask) (AnalysisSnapshot, error) {
	state, err := w.LockPage(ctx, call.PageID)
	if err != nil {
		return AnalysisSnapshot{}, err
	}
	if state.Page.ID != call.PageID || state.Page.ProjectID != call.ProjectID || state.Page.Kind != "image" {
		return AnalysisSnapshot{}, &biz.Error{Code: biz.CodeNotFound, Message: "Resource not found"}
	}
	if err = state.Writable(); err != nil {
		return AnalysisSnapshot{}, err
	}
	if state.Page.AssetID == nil {
		return AnalysisSnapshot{}, &biz.Error{Code: biz.CodeInvalid, Message: "Page has no readable image"}
	}
	language, err := w.SourceLanguage(ctx, call.ProjectID)
	if err != nil {
		return AnalysisSnapshot{}, err
	}
	raw, err := w.LiveSources(ctx, state.Page.ID)
	if err != nil {
		return AnalysisSnapshot{}, err
	}
	snapshot := AnalysisSnapshot{
		PageID:         state.Page.ID,
		SourceLanguage: language, AssetID: *state.Page.AssetID, InitialPage: len(raw) == 0,
	}
	snapshot.Sources = append([]editing.Source(nil), raw...)
	for i := range snapshot.Sources {
		snapshot.Sources[i].X = editing.RoundSourceCoordinatePointer(snapshot.Sources[i].X)
		snapshot.Sources[i].Y = editing.RoundSourceCoordinatePointer(snapshot.Sources[i].Y)
	}
	return snapshot, nil
}

// checkAnalysisPage re-checks the page an admitted analysis still works on before publishing.
func checkAnalysisPage(ctx context.Context, w Writer, call AnalysisTask) error {
	state, err := w.LockPage(ctx, call.Snapshot.PageID)
	if err != nil {
		return err
	}
	if state.Page.ID != call.PageID || state.Page.ProjectID != call.ProjectID {
		return &biz.Error{Code: biz.CodeConflict, Message: "Page belongs to another chapter"}
	}
	if state.Page.AssetID == nil || *state.Page.AssetID != call.Snapshot.AssetID {
		return &biz.Error{Code: biz.CodeConflict, Message: "Page image changed"}
	}
	if state.Page.Kind != "image" {
		return &biz.Error{Code: biz.CodeInvalid, Message: "Page recognition requires an image"}
	}
	if err := state.Writable(); err != nil {
		return err
	}
	// The chapter's own original language is part of the executed page, so a change refuses the write.
	language, err := w.SourceLanguage(ctx, call.ProjectID)
	if err != nil {
		return err
	}
	if !strings.EqualFold(language, call.Snapshot.SourceLanguage) {
		return &biz.Error{Code: biz.CodeConflict, Message: "Language pair changed"}
	}
	return nil
}

// prepareAnalysisResult preserves the complete recognized page, including every saved identity and
// newly discovered original. Saved positions and relative order stay fixed; new originals may fit between them.
func prepareRepairedAnalysisResult(call AnalysisTask, raw ModelResult) (ModelResult, error) {
	repaired, err := repairAnalysisResult(call.Snapshot.Sources, raw)
	if err != nil {
		return ModelResult{}, err
	}
	repaired, err = prepareAnalysisResult(call, repaired)
	if err != nil {
		return ModelResult{}, err
	}
	stats := describeAnalysisRepairs(call.Snapshot.Sources, raw, repaired)
	if stats.Any() {
		slog.Info("analysis repair", "task_id", call.ID, "project_id", call.ProjectID, "page_id", call.PageID,
			"reordered", stats.Reordered, "position_fixed", stats.PositionFixed)
	}
	return repaired, nil
}

func prepareAnalysisResult(call AnalysisTask, raw ModelResult) (ModelResult, error) {
	if err := (PageAnalysisInput{Sources: providerSources(call.Snapshot.Sources)}).ValidateResult(raw); err != nil {
		return ModelResult{}, err
	}
	result := ModelResult{Items: append([]Item{}, raw.Items...)}
	for i := range result.Items {
		result.Items[i].X = editing.RoundSourceCoordinatePointer(result.Items[i].X)
		result.Items[i].Y = editing.RoundSourceCoordinatePointer(result.Items[i].Y)
	}
	return result, nil
}
