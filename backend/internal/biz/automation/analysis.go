package automation

import (
	"context"
	"errors"
	"strings"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/editing"
)

// Analyze admits one page recognition call, freezing the page it captured: only the captured source
// identifiers may come back, and an initial page may discover new ones.
func (s *Service) Analyze(ctx context.Context, admission Admission, fileID int64, key string, in AnalyzeArguments) (AnalysisTask, error) {
	if err := s.validateAnalysisAdmission(admission, in.Mode); err != nil {
		return AnalysisTask{}, err
	}
	if in.FileVersionID <= 0 || in.SourceSetVersion < 0 {
		return AnalysisTask{}, &biz.Error{Code: biz.CodeInvalid, Message: "Invalid analysis arguments"}
	}
	node, err := s.repository.File(ctx, fileID)
	if err != nil {
		return AnalysisTask{}, err
	}
	var taskID int64
	err = s.repository.Within(ctx, admission.Actor.ID, func(w Writer) error {
		// The receipt captures once; replays do not re-check or re-enqueue live pages.
		ids, err := w.Operation(ctx, node.ProjectID, admission.Actor.ID, "analysis", key, in, func() ([]int64, error) {
			state, err := w.LockPage(ctx, in.FileVersionID)
			if err != nil {
				return nil, err
			}
			if state.File.ID != fileID || state.File.ProjectID != node.ProjectID {
				return nil, &biz.Error{Code: biz.CodeNotFound, Message: "Resource not found"}
			}
			if err := validateAnalysisPage(state, in); err != nil {
				return nil, err
			}
			language, err := w.SourceLanguage(ctx, node.ProjectID)
			if err != nil {
				return nil, err
			}
			call, finished, err := captureAnalysis(ctx, w, admission.Actor.ID, state, in, language)
			if err != nil {
				return nil, err
			}
			if !finished {
				if err := w.EnqueueAnalysis(ctx, call.ID); err != nil {
					return nil, err
				}
				if err := w.Notify(ctx, node.ProjectID, call.ID, "analysis"); err != nil {
					return nil, err
				}
			}
			return []int64{call.ID}, nil
		})
		if err != nil {
			return err
		}
		if len(ids) == 0 {
			return &biz.Error{Code: biz.CodeInvalid, Message: "Analysis was not admitted"}
		}
		taskID = ids[0]
		return nil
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
	case "both", "text", "markers":
	default:
		return &biz.Error{Code: biz.CodeInvalid, Message: "Invalid analysis mode"}
	}
	if !admission.CanEditSource {
		return &biz.Error{Code: biz.CodeForbidden, Message: "Permission denied"}
	}
	return nil
}

func validateAnalysisPage(state editing.PageState, in AnalyzeArguments) error {
	if state.File.Kind != "image" {
		return &biz.Error{Code: biz.CodeInvalid, Message: "Page recognition requires an image"}
	}
	if err := state.Writable(); err != nil {
		return err
	}
	if state.Version.NoText {
		return &biz.Error{Code: biz.CodeConflict, Message: "Page has no original text"}
	}
	if state.Version.SourceSetVersion != in.SourceSetVersion {
		return &biz.Error{Code: biz.CodeConflict, Message: "Source set changed"}
	}
	if state.Version.AssetID == nil {
		return &biz.Error{Code: biz.CodeInvalid, Message: "Page has no readable image"}
	}
	return nil
}

// captureAnalysis shares the same locked-page snapshot and manual-content policy for both scopes.
func captureAnalysis(ctx context.Context, w Writer, actorID int64, state editing.PageState, in AnalyzeArguments, language string) (AnalysisTask, bool, error) {
	raw, err := w.LiveSources(ctx, state.Version.ID)
	if err != nil {
		return AnalysisTask{}, false, err
	}
	// Initial status comes from all live lines; ignored lines must not rediscover text.
	snapshot := AnalysisSnapshot{SourceLanguage: language, AssetID: *state.Version.AssetID, InitialPage: len(raw) == 0}
	for _, source := range raw {
		if source.Requirement != "ignored" && source.Requirement != "separator" {
			snapshot.Sources = append(snapshot.Sources, source)
		}
	}
	finished := skippedEntirely(snapshot, in)
	skipped := 0
	if finished {
		skipped = len(snapshot.Sources)
	}
	call, err := w.CreateAnalysis(ctx, state.File.ProjectID, state.File.ID, actorID, in, snapshot, skipped)
	if err != nil {
		return AnalysisTask{}, false, err
	}
	if finished {
		if err := w.FinishAnalysis(ctx, call, 0, skipped, map[string]int64{}); err != nil {
			return AnalysisTask{}, false, err
		}
	}
	return call, finished, nil
}

// ChangeAnalysis records a retry or a cancellation of one analysis call.
func (s *Service) ChangeAnalysis(ctx context.Context, actor biz.Actor, id int64, retry bool) (AnalysisTask, error) {
	var value AnalysisTask
	err := s.repository.Within(ctx, actor.ID, func(w Writer) error {
		current, err := w.LockAnalysis(ctx, id)
		if err != nil {
			return err
		}
		if current.InitiatedBy != actor.ID && !actor.Admin {
			return &biz.Error{Code: biz.CodeForbidden, Message: "Permission denied"}
		}
		if retry {
			if current.Status != "failed" {
				return &biz.Error{Code: biz.CodeConflict, Message: "Only failed calls can be retried"}
			}
			page, err := w.LockPage(ctx, current.FileVersionID)
			if err != nil {
				return err
			}
			if err = page.Writable(); err != nil {
				return err
			}
		} else if current.Status == "succeeded" {
			return &biz.Error{Code: biz.CodeConflict, Message: "Call already finished"}
		}
		value, err = w.ChangeAnalysis(ctx, current, retry)
		if err != nil {
			return err
		}
		if retry {
			return w.EnqueueAnalysis(ctx, value.ID)
		}
		return nil
	})
	if err != nil {
		return AnalysisTask{}, err
	}
	return value, nil
}

// RunAnalysis stages one admitted page analysis for review; only ApplyAnalysis writes originals.
func (s *Service) RunAnalysis(ctx context.Context, id int64) error {
	return s.runExclusive(ctx, "analysis", id, func() error { return s.runAnalysis(ctx, id) }, func() (bool, error) {
		call, err := s.repository.Analysis(ctx, id)
		return call.Status == "queued" || call.Status == "running" || call.Status == "awaiting_save" || call.Status == "succeeded", err
	})
}

func (s *Service) runAnalysis(ctx context.Context, id int64) error {
	call, claimed, err := s.repository.ClaimAnalysis(ctx, id)
	if err != nil {
		return err
	}
	if !claimed {
		return nil
	}
	if call.Result == nil {
		if s.analyzer == nil || s.store == nil {
			return s.failAnalysis(ctx, call, "model_unavailable", &biz.Error{Code: biz.CodeUnavailable, Message: "Page analysis model is not configured"})
		}
		// The page is re-checked in a short transaction immediately before the paid call, and a page
		// with nothing left to write is closed instead of being sent.
		finished := false
		err = s.repository.Within(ctx, call.InitiatedBy, func(w Writer) error {
			current, err := w.LockAnalysis(ctx, call.ID)
			if err != nil {
				return err
			}
			if current.Status == "cancelled" || current.Status == "succeeded" || current.Status == "awaiting_save" {
				finished = true
				return nil
			}
			if err = checkAnalysisPage(ctx, w, current); err != nil {
				return err
			}
			// What is left to write is decided on the live rows, not on the captured snapshot: lines
			// answered or repositioned by hand meanwhile give the call nothing to do.
			mode := current.Arguments.Mode
			writable := 0
			for _, source := range current.Snapshot.Sources {
				live, err := w.LoadSource(ctx, source.ID)
				if err != nil {
					return err
				}
				if live.Source.Archived || live.FileArchived || !live.CurrentVersion || live.Source.Version != source.Version {
					continue
				}
				switch mode {
				case "markers":
					writable++
				case "text":
					if strings.TrimSpace(live.Source.Content) == "" || current.Arguments.Overwrite {
						writable++
					}
				default:
					if strings.TrimSpace(live.Source.Content) == "" || current.Arguments.Overwrite ||
						live.Source.X == nil || live.Source.Y == nil || live.Source.PositionType == nil {
						writable++
					}
				}
			}
			if current.Snapshot.InitialPage && len(current.Snapshot.Sources) == 0 {
				writable++
			}
			if writable == 0 {
				finished = true
				return w.FinishAnalysis(ctx, current, 0, len(current.Snapshot.Sources), map[string]int64{})
			}
			return nil
		})
		if err != nil {
			return s.failAnalysis(ctx, call, "page_changed", err)
		}
		if finished {
			// Cancelled, already decided, or nothing left to write: no paid call is made.
			return nil
		}
		image, contentType, err := s.loadAnalysisImage(ctx, call)
		if err != nil {
			return s.failAnalysis(ctx, call, "image_unavailable", err)
		}
		result, metadata, err := s.analyzer.AnalyzePage(ctx, PageAnalysisInput{
			Image:          image,
			ContentType:    contentType,
			SourceLanguage: call.Snapshot.SourceLanguage,
			Sources:        providerSources(call.Snapshot.Sources),
			InitialPage:    call.Snapshot.InitialPage,
			Mode:           call.Arguments.Mode,
		})
		if err != nil {
			return s.failAnalysis(ctx, call, "model_failed", err)
		}
		receiptCtx, cancel := taskReceiptContext(ctx)
		stored, err := s.repository.SaveAnalysisResponse(receiptCtx, id, result, metadata)
		cancel()
		if err != nil {
			return s.failAnalysis(ctx, call, "response_save_failed", err)
		}
		call = stored
	}
	if call.Result == nil {
		return s.failAnalysis(ctx, call, "invalid_model_output", &biz.Error{Code: biz.CodeInvalid, Message: "Model returned no result"})
	}
	result := *call.Result
	if err = validateAnalysisResult(call.Snapshot, result); err != nil {
		return s.failAnalysis(ctx, call, "invalid_model_output", err)
	}
	err = s.repository.Within(ctx, call.InitiatedBy, func(w Writer) error {
		current, err := w.LockAnalysis(ctx, id)
		if err != nil {
			return err
		}
		if current.Status == "cancelled" || current.Status == "succeeded" || current.Status == "awaiting_save" {
			return nil
		}
		if err = checkAnalysisPage(ctx, w, current); err != nil {
			return err
		}
		if len(result.Items) == 0 {
			return w.FinishAnalysis(ctx, current, 0, len(current.Snapshot.Sources), map[string]int64{})
		}
		return w.StageAnalysis(ctx, current)
	})
	if err != nil {
		return s.failAnalysis(ctx, call, "commit_failed", err)
	}
	return nil
}

// applyAnalysis writes only what the captured page allows: the captured source identifiers, or the
// discovered ones of an initial page, and only the fields the caller's mode applies.
func (s *Service) applyAnalysis(ctx context.Context, w analysisSubmission, call AnalysisTask, result ModelResult) error {
	applied := map[string]int64{}
	mode := call.Arguments.Mode
	known := map[int64]editing.Source{}
	for _, source := range call.Snapshot.Sources {
		known[source.ID] = source
	}
	filled, skipped := 0, 0
	for _, item := range result.Items {
		if item.SourceID == nil {
			// Discovering text only makes sense on an initial page, and a marker-only run over a page
			// without lines has nothing to position.
			if !call.Snapshot.InitialPage || mode == "markers" {
				skipped++
				continue
			}
			content := deref(item.Content)
			if strings.TrimSpace(content) == "" || item.X == nil || item.Y == nil || item.PositionType == nil {
				skipped++
				continue
			}
			source := editing.Source{
				OrderKey:     int64(filled + 1),
				Content:      content,
				X:            item.X,
				Y:            item.Y,
				PositionType: item.PositionType,
				Requirement:  "required",
			}
			created, err := editing.AddSource(ctx, w, editing.SourceDraft{VersionID: call.FileVersionID, Source: source})
			if err != nil {
				return err
			}
			applied[item.ItemKey] = created.ID
			filled++
			continue
		}
		previous, ok := known[*item.SourceID]
		if !ok {
			skipped++
			continue
		}
		// One line a human touched meanwhile is skipped on its own; the rest of the answer still
		// applies, because the captured revision no longer describes that line.
		live, err := w.LoadSource(ctx, previous.ID)
		if err != nil {
			return err
		}
		if live.Source.Archived || live.FileArchived || !live.CurrentVersion || live.Source.Version != previous.Version {
			skipped++
			continue
		}
		patch := editing.SourcePatch{ExpectedVersion: live.Source.Version}
		if (mode == "both" || mode == "text") && item.Content != nil && strings.TrimSpace(*item.Content) != "" &&
			(call.Arguments.Overwrite || strings.TrimSpace(live.Source.Content) == "") {
			// The revision check above preserves every manual edit made after admission.
			patch.Content = item.Content
		}
		if mode == "both" || mode == "markers" {
			hasMarker := live.Source.X != nil && live.Source.Y != nil && live.Source.PositionType != nil
			if item.X != nil && item.Y != nil && (mode == "markers" || !hasMarker || call.Arguments.Overwrite) {
				patch.X, patch.Y = item.X, item.Y
				if item.PositionType != nil {
					patch.PositionType = item.PositionType
				} else if hasMarker {
					patch.PositionType = live.Source.PositionType
				}
			}
		}
		if patch.Content == nil && patch.X == nil && patch.PositionType == nil {
			skipped++
			continue
		}
		if _, err := editing.EditSource(ctx, w, editing.EditSourceCommand{ID: previous.ID, Patch: patch}); err != nil {
			return err
		}
		applied[item.ItemKey] = previous.ID
		filled++
	}
	return w.FinishAnalysis(ctx, call, filled, skipped, applied)
}

// ApplyAnalysis saves the reviewed result explicitly; inference itself never edits originals.
func (s *Service) ApplyAnalysis(ctx context.Context, actor biz.Actor, id int64, result ModelResult) (AnalysisTask, error) {
	err := s.repository.Within(ctx, actor.ID, func(w Writer) error {
		current, err := w.LockAnalysis(ctx, id)
		if err != nil {
			return err
		}
		if current.Status == "succeeded" {
			return nil
		}
		if current.Status != "awaiting_save" {
			return &biz.Error{Code: biz.CodeConflict, Message: "Analysis is not awaiting save"}
		}
		if err := validateReviewedResult(current.Result, result); err != nil {
			return err
		}
		if err := validateAnalysisResult(current.Snapshot, result); err != nil {
			return err
		}
		if err := checkAnalysisPage(ctx, w, current); err != nil {
			return err
		}
		current.Result = &result
		return s.applyAnalysis(ctx, w, current, result)
	})
	if err != nil {
		return AnalysisTask{}, err
	}
	return s.repository.Analysis(ctx, id)
}

func (s *Service) failAnalysis(ctx context.Context, call AnalysisTask, code string, cause error) error {
	receiptCtx, cancel := taskReceiptContext(ctx)
	defer cancel()
	if err := s.repository.FailAnalysis(receiptCtx, call.ID, code); err != nil {
		return errors.Join(cause, err)
	}
	return cause
}

// checkAnalysisPage re-checks the page an admitted analysis still works on.
func checkAnalysisPage(ctx context.Context, w Writer, call AnalysisTask) error {
	state, err := w.LockPage(ctx, call.FileVersionID)
	if err != nil {
		return err
	}
	if state.File.ID != call.FileID || state.File.ProjectID != call.ProjectID {
		return &biz.Error{Code: biz.CodeConflict, Message: "Page belongs to another chapter"}
	}
	if state.File.Kind != "image" {
		return &biz.Error{Code: biz.CodeInvalid, Message: "Page recognition requires an image"}
	}
	if err := state.Writable(); err != nil {
		return err
	}
	if state.Version.NoText {
		// A page declared empty has nothing to recognise.
		return &biz.Error{Code: biz.CodeConflict, Message: "Page has no original text"}
	}
	if state.Version.SourceSetVersion != call.Arguments.SourceSetVersion {
		return &biz.Error{Code: biz.CodeConflict, Message: "Source set changed"}
	}
	// The chapter's own original language is part of what was captured, so a change refuses the write.
	language, err := w.SourceLanguage(ctx, call.ProjectID)
	if err != nil {
		return err
	}
	if !strings.EqualFold(language, call.Snapshot.SourceLanguage) {
		return &biz.Error{Code: biz.CodeConflict, Message: "Language pair changed"}
	}
	return nil
}

// skippedEntirely reports a page that cannot produce anything the caller asked for: markers need a
// known line to move, and a text run over lines that already carry original text has no work.
func skippedEntirely(snapshot AnalysisSnapshot, args AnalyzeArguments) bool {
	if len(snapshot.Sources) == 0 {
		// Nothing was captured to position, and only an initial page may discover new text.
		return !snapshot.InitialPage || args.Mode == "markers"
	}
	if args.Mode == "markers" {
		return false
	}
	if args.Overwrite {
		return false
	}
	for _, source := range snapshot.Sources {
		if strings.TrimSpace(source.Content) == "" {
			return false
		}
		if args.Mode == "both" && (source.X == nil || source.Y == nil || source.PositionType == nil) {
			// A missing marker is still work even when the text is already there.
			return false
		}
	}
	return true
}
