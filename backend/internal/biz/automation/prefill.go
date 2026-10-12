package automation

import (
	"context"
	"errors"
	"strings"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/editing"
)

// Start admits one prefill request and freezes everything the worker needs: the task row, its enqueue
// job and the operation receipt land in one transaction.
func (s *Service) Start(ctx context.Context, admission Admission, projectID int64, key string, in StartInput) ([]int64, error) {
	if s.generator == nil {
		return nil, &biz.Error{Code: biz.CodeUnavailable, Message: "Translation model is not configured"}
	}
	if in.TargetID <= 0 {
		return nil, &biz.Error{Code: biz.CodeInvalid, Message: "target_id required"}
	}
	if in.ExistingSourcesOnly && len(in.Replace) > 0 {
		return nil, &biz.Error{Code: biz.CodeInvalid, Message: "Automatic translation only fills missing translations"}
	}
	replacements := map[int64]Replacement{}
	for _, entry := range in.Replace {
		if entry.TranslationID <= 0 || entry.ExpectedVersion < 1 {
			return nil, &biz.Error{Code: biz.CodeInvalid, Message: "Invalid replacement"}
		}
		replacements[entry.TranslationID] = entry
	}
	ids := []int64{}
	err := s.repository.Within(ctx, admission.Actor.ID, func(w Writer) error {
		pair, err := w.LanguagePair(ctx, projectID, in.TargetID)
		if err != nil {
			return err
		}
		// One request receipt covers the whole request: the key is resolved once, and a replay returns
		// the identifiers that were created the first time, whatever the pages look like now.
		created, err := w.Operation(ctx, projectID, admission.Actor.ID, "prefill", key, in, func() ([]int64, error) {
			pages, err := w.Pages(ctx, projectID, in.ScopeFileID)
			if err != nil {
				return nil, err
			}
			var states map[int64]editing.PageState
			if in.ScopeFileID == nil {
				states, err = lockBatchPages(ctx, w, pages)
				if err != nil {
					return nil, err
				}
			}
			ids := []int64{}
			for _, page := range pages {
				if page.ActiveVersionID == nil {
					continue
				}
				state := states[page.ID]
				if in.ScopeFileID != nil {
					state, err = w.LockPage(ctx, *page.ActiveVersionID)
					if err != nil {
						return nil, err
					}
				}
				if err := state.Writable(); err != nil {
					return nil, err
				}
				if state.Version.NoText {
					continue
				}
				sources, err := w.LiveSources(ctx, state.Version.ID)
				if err != nil {
					return nil, err
				}
				var assetID int64
				if state.Version.AssetID != nil {
					assetID = *state.Version.AssetID
				}
				selected := []SourceInput{}
				for _, source := range sources {
					if source.Requirement == "separator" || source.Requirement == "ignored" {
						continue
					}
					if in.ExistingSourcesOnly && strings.TrimSpace(source.Content) == "" {
						continue
					}
					if !admission.CanEditTranslation {
						// An existing original line is answered through its shared current translation.
						continue
					}
					current, err := w.LoadForSource(ctx, source.ID, in.TargetID)
					if err != nil {
						return nil, err
					}
					entry := SourceInput{Source: source, Current: currentText(current)}
					if current.Exists {
						replacement, replaced := replacements[current.Current.ID]
						if strings.TrimSpace(current.Current.Content) != "" && !replaced {
							continue
						}
						if replaced {
							if replacement.ExpectedVersion != current.Current.Version {
								return nil, &biz.Error{Code: biz.CodeConflict, Message: "Translation version changed"}
							}
							entry.Replace = &replacement
						}
					}
					selected = append(selected, entry)
				}
				// Only a page with no captured original text at all is an initial page. A page whose lines
				// were all filtered out because they are already answered by hand contributes nothing: it
				// returns an empty batch instead of being recognised again.
				initial := !in.ExistingSourcesOnly && len(sources) == 0 && page.Kind == "image" && admission.CanEditSource && admission.CanEditTranslation
				if len(selected) == 0 && !initial {
					continue
				}
				if initial && assetID == 0 {
					continue
				}
				if initial && in.ScopeFileID == nil {
					// A successful empty discovery already answered this page for this source set.
					// Explicit single-page requests remain available to correct a missed line.
					empty, err := w.EmptyDiscovery(ctx, state.Version)
					if err != nil {
						return nil, err
					}
					if empty {
						continue
					}
				}
				frozen, references, err := w.CaptureContext(ctx, projectID, in.TargetID, page.ID)
				if err != nil {
					return nil, err
				}
				frozen = boundContext(frozen)
				terms, glossaryTruncated := boundTerms(references)
				frozen.GlossaryTruncated = glossaryTruncated
				input := Input{
					FileID:           page.ID,
					FileVersionID:    *page.ActiveVersionID,
					AssetID:          assetID,
					SourceSetVersion: state.Version.SourceSetVersion,
					SourceLanguage:   pair.Source,
					TargetLanguage:   pair.Target,
					Sources:          selected,
					Terms:            terms,
					InitialPage:      initial,
					Context:          &frozen,
				}
				task, err := w.CreateTask(ctx, projectID, in.TargetID, admission.Actor.ID, key, input)
				if err != nil {
					return nil, err
				}
				if in.ScopeFileID != nil {
					if err := w.EnqueueTask(ctx, task.ID); err != nil {
						return nil, err
					}
				}
				ids = append(ids, task.ID)
			}
			if in.ScopeFileID == nil && len(ids) > 0 {
				if err := w.EnqueueTaskBatch(ctx, ids); err != nil {
					return nil, err
				}
				if err := w.Notify(ctx, projectID, ids[0], "prefill"); err != nil {
					return nil, err
				}
			}
			return ids, nil
		})
		if err != nil {
			return err
		}
		ids = created
		return nil
	})
	if err != nil {
		return nil, err
	}
	return ids, nil
}

// Run stages one admitted prefill for review. The model call stays outside transactions, and retries
// reuse the first stored response; only Apply writes the page.
func (s *Service) Run(ctx context.Context, id int64) error {
	return s.runExclusive(ctx, "prefill", id, func() error { return s.runPrefill(ctx, id) }, func() (bool, error) {
		task, err := s.repository.Task(ctx, id)
		return task.Status == "queued" || task.Status == "running" || task.Status == "awaiting_save" || task.Status == "succeeded", err
	})
}

func (s *Service) runPrefill(ctx context.Context, id int64) error {
	task, claimed, err := s.repository.ClaimTask(ctx, id)
	if err != nil {
		return err
	}
	if !claimed {
		return nil
	}
	// A stored answer is the paid answer: it is validated and staged without calling the model
	// again and without reading the image, so a retry never pays twice and never needs a provider.
	if task.Result == nil {
		if s.generator == nil {
			return s.failTask(ctx, task, "model_unavailable", &biz.Error{Code: biz.CodeUnavailable, Message: "Translation model is not configured"})
		}
		eligible, err := s.preflight(ctx, task)
		if err != nil {
			return s.failTask(ctx, task, "preflight_failed", err)
		}
		if !eligible {
			// Everything the task was admitted for is already answered by hand.
			err = s.repository.Within(ctx, task.InitiatedBy, func(w Writer) error {
				current, err := w.LockTask(ctx, task.ID)
				if err != nil {
					return err
				}
				if current.Status == "cancelled" || current.Status == "succeeded" || current.Status == "awaiting_save" {
					return nil
				}
				return w.FinishTask(ctx, current, 0, len(current.Input.Sources), map[string]int64{})
			})
			return err
		}
		// A text page carries no image: only a page with a frozen asset is read and sent.
		var image []byte
		var contentType string
		if task.Input.AssetID != 0 {
			image, contentType, err = s.loadTaskImage(ctx, task)
			if err != nil {
				return s.failTask(ctx, task, "image_unavailable", err)
			}
		}
		result, metadata, err := s.generator.GenerateTranslations(ctx, modelInput(task.Input, image, contentType))
		if err != nil {
			return s.failTask(ctx, task, "model_failed", err)
		}
		receiptCtx, cancel := taskReceiptContext(ctx)
		stored, err := s.repository.SaveTaskResponse(receiptCtx, id, result, metadata)
		cancel()
		if err != nil {
			return s.failTask(ctx, task, "response_save_failed", err)
		}
		// The stored response is the only output from here on, whether it was just written or reused.
		task = stored
	}
	if task.Result == nil {
		return s.failTask(ctx, task, "invalid_model_output", &biz.Error{Code: biz.CodeInvalid, Message: "Model returned no result"})
	}
	result := *task.Result
	if err = validateResult(task.Input, result); err != nil {
		return s.failTask(ctx, task, "invalid_model_output", err)
	}
	err = s.repository.Within(ctx, task.InitiatedBy, func(w Writer) error {
		current, err := w.LockTask(ctx, id)
		if err != nil {
			return err
		}
		if current.Status == "cancelled" || current.Status == "succeeded" || current.Status == "awaiting_save" {
			return nil
		}
		if err = compatiblePage(ctx, w, current.ProjectID, current.TargetID, current.Input); err != nil {
			return err
		}
		if len(result.Items) == 0 {
			return w.FinishTask(ctx, current, 0, len(current.Input.Sources), map[string]int64{})
		}
		return w.StageTask(ctx, current)
	})
	if err != nil {
		return s.failTask(ctx, task, "commit_failed", err)
	}
	return nil
}

// preflight reports whether an admitted task still has anything worth paying for.
func (s *Service) preflight(ctx context.Context, task PrefillTask) (bool, error) {
	eligible := false
	err := s.repository.Within(ctx, task.InitiatedBy, func(w Writer) error {
		// The page is re-checked before anything is paid for, in the same short transaction the
		// submission will use.
		current, err := w.LockTask(ctx, task.ID)
		if err != nil {
			return err
		}
		if current.Status == "cancelled" || current.Status == "succeeded" || current.Status == "awaiting_save" {
			return nil
		}
		if err = compatiblePage(ctx, w, current.ProjectID, current.TargetID, current.Input); err != nil {
			return err
		}
		if current.Input.InitialPage {
			// A page with no captured line at all is discovered first: that is the admitted work.
			eligible = true
			return nil
		}
		for _, entry := range current.Input.Sources {
			state, err := w.LoadSource(ctx, entry.Source.ID)
			if err != nil {
				return err
			}
			if state.Source.Archived || state.FileArchived || !state.CurrentVersion {
				continue
			}
			if state.Source.TextVersion != entry.Source.TextVersion {
				// The original line changed while the task waited: its captured answer no longer fits.
				continue
			}
			pair, err := w.LoadForSource(ctx, entry.Source.ID, current.TargetID)
			if err != nil {
				return err
			}
			if !sameCurrent(currentText(pair), entry.Current) {
				continue
			}
			if pair.Exists && strings.TrimSpace(pair.Current.Content) != "" && entry.Replace == nil {
				// A human draft already answers this line.
				continue
			}
			eligible = true
			break
		}
		return nil
	})
	if err != nil {
		return false, err
	}
	return eligible, nil
}

// apply saves the reviewed answer through the shared editing commands. A manual revision written
// after capture is never overwritten.
func (s *Service) apply(ctx context.Context, w prefillSubmission, task PrefillTask, result ModelResult, actor biz.Actor) error {
	applied := map[string]int64{}
	known := make(map[int64]SourceInput, len(task.Input.Sources))
	for _, entry := range task.Input.Sources {
		known[entry.Source.ID] = entry
	}
	filled, skipped := 0, 0
	for _, item := range result.Items {
		if task.Input.InitialPage {
			// A discovered line is created first and answered second: both writes go through the shared
			// editing commands, and only a genuinely new bubble is created here.
			// Result validation has already required text and a complete marker for each discovery.
			content := deref(item.Content)
			created, err := editing.AddSource(ctx, w, editing.SourceDraft{
				VersionID: task.Input.FileVersionID,
				Source: editing.Source{
					OrderKey:     int64(filled + 1),
					Content:      content,
					X:            item.X,
					Y:            item.Y,
					PositionType: item.PositionType,
					Requirement:  "required",
				},
			})
			if err != nil {
				return err
			}
			pair, err := w.LoadForSource(ctx, created.ID, task.TargetID)
			if err != nil {
				return err
			}
			if _, err = editing.SaveCurrent(ctx, w, actor, pair, item.Translation); err != nil {
				return err
			}
			applied[item.ItemKey] = created.ID
			filled++
			continue
		}
		entry, found := known[*item.SourceID]
		if !found {
			skipped++
			continue
		}
		state, err := w.LoadSource(ctx, entry.Source.ID)
		if err != nil {
			return err
		}
		if state.Source.Archived || state.FileArchived || !state.CurrentVersion || state.Source.TextVersion != entry.Source.TextVersion {
			// The original line or the page moved while inference ran.
			skipped++
			continue
		}
		pair, err := w.LoadForSource(ctx, entry.Source.ID, task.TargetID)
		if err != nil {
			return err
		}
		if !sameCurrent(currentText(pair), entry.Current) {
			// A draft written while inference ran wins over the machine answer.
			skipped++
			continue
		}
		if _, err = editing.SaveCurrent(ctx, w, actor, pair, item.Translation); err != nil {
			return err
		}
		applied[item.ItemKey] = entry.Source.ID
		filled++
	}
	return w.FinishTask(ctx, task, filled, skipped, applied)
}

// Apply saves a reviewed prefill through the editing commands under the current user's attribution.
func (s *Service) Apply(ctx context.Context, actor biz.Actor, id int64, result ModelResult) (PrefillTask, error) {
	err := s.repository.Within(ctx, actor.ID, func(w Writer) error {
		current, err := w.LockTask(ctx, id)
		if err != nil {
			return err
		}
		if current.Status == "succeeded" {
			return nil
		}
		if current.Status != "awaiting_save" {
			return &biz.Error{Code: biz.CodeConflict, Message: "Translation is not awaiting save"}
		}
		if err := validateReviewedResult(current.Result, result); err != nil {
			return err
		}
		if err := validateTranslationResult(current.Input, result, true); err != nil {
			return err
		}
		if err := compatiblePage(ctx, w, current.ProjectID, current.TargetID, current.Input); err != nil {
			return err
		}
		current.Result = &result
		return s.apply(ctx, w, current, result, actor)
	})
	if err != nil {
		return PrefillTask{}, err
	}
	return s.repository.Task(ctx, id)
}

func (s *Service) failTask(ctx context.Context, task PrefillTask, code string, cause error) error {
	receiptCtx, cancel := taskReceiptContext(ctx)
	defer cancel()
	if err := s.repository.FailTask(receiptCtx, task.ID, code); err != nil {
		return errors.Join(cause, err)
	}
	return cause
}

// compatiblePage re-checks the page an admitted prefill still works on.
func compatiblePage(ctx context.Context, w Writer, projectID int64, targetID int64, input Input) error {
	pair, err := w.LanguagePair(ctx, projectID, targetID)
	if err != nil {
		return err
	}
	if !strings.EqualFold(pair.Source, input.SourceLanguage) || !strings.EqualFold(pair.Target, input.TargetLanguage) {
		return &biz.Error{Code: biz.CodeConflict, Message: "Language pair changed"}
	}
	state, err := w.LockPage(ctx, input.FileVersionID)
	if err != nil {
		return err
	}
	if err := state.Writable(); err != nil {
		return err
	}
	if state.Version.NoText {
		// A page declared empty has nothing to translate.
		return &biz.Error{Code: biz.CodeConflict, Message: "Page has no original text"}
	}
	if state.Version.SourceSetVersion != input.SourceSetVersion {
		return &biz.Error{Code: biz.CodeConflict, Message: "Source set changed"}
	}
	return nil
}

// sameCurrent reports whether two frozen drafts are the same stored revision.
func sameCurrent(value *CurrentText, previous *CurrentText) bool {
	if value == nil || previous == nil {
		return value == previous
	}
	return value.ID == previous.ID && value.Version == previous.Version
}

// currentText projects the stored draft of one pair.
func currentText(value editing.Pair) *CurrentText {
	if !value.Exists {
		return nil
	}
	return &CurrentText{
		ID:       value.Current.ID,
		Version:  value.Current.Version,
		Content:  value.Current.Content,
		Selected: value.Current.Selected,
	}
}
