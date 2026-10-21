package automation

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"time"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/tasks"
	"poncis/backend/internal/biz/terminology"
)

// TermTaskProject is an already authorized chapter in the frozen processing order.
// SkipEmpty is the all-chapters admission policy, not a model option.
type TermTaskProject struct {
	ID        int64
	Name      string
	SkipEmpty bool
}

type TermTask struct {
	tasks.Base
	GroupID int64
	Ordinal int
	// Result exists only for execution and short-lived result delivery.
	Result        *TermExtractionResult
	SkippedReason string
}

func (t TermTask) Metadata() tasks.Metadata {
	t.Base.Kind = tasks.KindTerms
	return t.Base
}

func (t TermTask) Actions(ctx tasks.ActionContext) tasks.Actions {
	p := ctx.Access.Projects[t.ProjectID]
	actions := t.Base.Evaluate(ctx, p.Read && p.Manage, p.Read && p.Manage)
	if ctx.GroupActive {
		actions.CanRetry = false
	}
	if ctx.GroupStopped {
		actions.CanCancel = false
	}
	return actions
}

var _ tasks.Task = TermTask{}

type TermTaskGroup struct {
	ID, ProjectSetID, InitiatedBy int64
	Scope                         string
	Cancelled                     bool
}

// TermTaskWriter owns one short admission or receipt transaction. It never reads roles.
type TermTaskWriter interface {
	LockProject(context.Context, int64) (bool, error)
	LanguagePair(context.Context, int64) (LanguagePair, error)
	TermInput(context.Context, int64) (TermExtractionInput, error)
	NextID(context.Context) (int64, error)
	RecordWorkRun(context.Context, tasks.Record) (int64, error)
	CreateTermTask(context.Context, TermTask) error
	LockGroup(context.Context, int64) (TermTaskGroup, error)
	LockTermTask(context.Context, int64) (TermTask, error)
	ClaimTermTask(context.Context, TermTask) (TermTask, error)
	// FinishTermTask reports whether this transaction changed the receipt; callers
	// may report that transition only after Within commits successfully.
	FinishTermTask(context.Context, TermTask, *TermExtractionResult, string) (bool, error)
	QueueTermGroup(context.Context, int64) error
	CancelTermTask(context.Context, TermTask) (TermTask, error)
	FailTermGroup(context.Context, int64) error
}

type TermTaskRepository interface {
	Task(context.Context, int64) (TermTask, error)
	Group(context.Context, int64) (TermTaskGroup, []TermTask, error)
	Within(context.Context, func(TermTaskWriter) error) error
	// Execution serializes the project set without holding a SQL transaction over inference.
	Execution(context.Context, int64, func(TermTaskRepository) error) error
}

type TermTaskService struct {
	repository TermTaskRepository
	extractor  TermExtractor
}

// A queued extraction reads the whole chapter, so one large chapter may use the full inference
// budget instead of being cut off like a short page request.
const termExtractionTimeout = 150 * time.Second

// ErrTermTaskYield leaves unfinished receipts queued for the next finite worker slice.
var ErrTermTaskYield = errors.New("term task execution needs another worker slice")

func NewTermTaskService(repository TermTaskRepository, extractor TermExtractor) (*TermTaskService, error) {
	if repository == nil {
		return nil, errors.New("term task service requires a repository")
	}
	return &TermTaskService{repository: repository, extractor: extractor}, nil
}

// Start admits chapters in their frozen order. It stores only identity and the stable skip decision;
// the chapter's text and formal terms are read again for each execution.
func (s *TermTaskService) Start(ctx context.Context, actor biz.Actor, projectSetID int64, projects []TermTaskProject) (int64, error) {
	if actor.ID <= 0 || projectSetID <= 0 || len(projects) == 0 {
		return 0, &biz.Error{Code: biz.CodeInvalid, Message: "Invalid terminology task request"}
	}
	scope, projectID := "project_set", int64(0)
	if len(projects) == 1 && !projects[0].SkipEmpty {
		scope, projectID = "project", projects[0].ID
	}
	seen := map[int64]bool{}
	for _, project := range projects {
		if project.ID <= 0 || seen[project.ID] {
			return 0, &biz.Error{Code: biz.CodeInvalid, Message: "Invalid terminology task chapters"}
		}
		seen[project.ID] = true
	}
	var groupID int64
	err := s.repository.Within(ctx, func(w TermTaskWriter) error {
		if s.extractor == nil {
			return &biz.Error{Code: biz.CodeUnavailable, Reason: biz.ReasonTermExtractionNotConfigured, Message: "Term extraction model is not configured"}
		}
		children := make([]TermTask, 0, len(projects))
		targets := make([]tasks.Target, 0, len(projects))
		queued := false
		var err error
		for ordinal, project := range projects {
			archived, err := w.LockProject(ctx, project.ID)
			if err != nil {
				return err
			}
			if archived {
				return &biz.Error{Code: biz.CodeConflict, Message: "Project is archived"}
			}
			pair, err := w.LanguagePair(ctx, project.ID)
			if err != nil {
				return err
			}
			if pair.ProjectSetID != projectSetID {
				return &biz.Error{Code: biz.CodeInvalid, Message: "Chapter does not belong to this work"}
			}
			// The empty-chapter decision stays synchronous and stable; it is not a model input.
			input, err := w.TermInput(ctx, project.ID)
			if err != nil {
				return err
			}
			child := TermTask{Base: tasks.Base{ProjectID: project.ID, InitiatedBy: actor.ID, Status: tasks.StatusQueued},
				Ordinal: ordinal}
			if len(input.Pairs) == 0 {
				if !project.SkipEmpty {
					return &biz.Error{Code: biz.CodeInvalid, Reason: biz.ReasonNoSavedOriginalText, Message: "No eligible saved original text"}
				}
				child.Status, child.SkippedReason = tasks.StatusSucceeded, biz.ReasonNoSavedOriginalText
			} else {
				queued = true
			}
			if child.ID, err = w.NextID(ctx); err != nil {
				return err
			}
			children = append(children, child)
			targets = append(targets, tasks.Target{TaskID: child.ID, ProjectID: project.ID, Name: project.Name})
		}
		groupID, err = w.RecordWorkRun(ctx, tasks.Record{Kind: tasks.KindTerms, Scope: scope, ProjectSetID: projectSetID, ProjectID: projectID, ActorID: actor.ID, Targets: targets})
		if err != nil {
			return err
		}
		for _, child := range children {
			child.GroupID = groupID
			if err = w.CreateTermTask(ctx, child); err != nil {
				return err
			}
		}
		if queued {
			return w.QueueTermGroup(ctx, groupID)
		}
		return nil
	})
	return groupID, err
}

func (s *TermTaskService) Get(ctx context.Context, id int64) (TermTask, error) {
	return s.repository.Task(ctx, id)
}

// Run resumes saved chapter receipts in order, reading each chapter's current data at execution.
// A paid failure belongs to that chapter; an infrastructure interruption belongs to the queue and
// does not erase completed work.
func (s *TermTaskService) Run(ctx context.Context, groupID int64) error {
	err := s.repository.Execution(ctx, groupID, func(repository TermTaskRepository) error {
		group, children, err := repository.Group(ctx, groupID)
		if err != nil {
			return err
		}
		// Later chapters use the proposals already produced in this group as temporary dedup context.
		accumulated := []ProposedTerm{}
		for _, child := range children {
			if child.Status == tasks.StatusSucceeded {
				if child.Result != nil {
					accumulated = append(accumulated, child.Result.Proposals...)
				}
				continue
			}
			if child.Status != tasks.StatusQueued && child.Status != tasks.StatusRunning {
				continue
			}
			if err = ctx.Err(); err != nil {
				return err
			}
			if deadline, bounded := ctx.Deadline(); bounded && time.Until(deadline) < termExtractionTimeout+10*time.Second {
				return ErrTermTaskYield
			}
			var input TermExtractionInput
			var current TermTask
			claimed, interrupted := false, false
			err = repository.Within(ctx, func(w TermTaskWriter) error {
				parent, err := w.LockGroup(ctx, groupID)
				if err != nil || parent.Cancelled {
					return err
				}
				current, err = w.LockTermTask(ctx, child.ID)
				if err != nil || (current.Status != tasks.StatusQueued && current.Status != tasks.StatusRunning) {
					return err
				}
				if current.Status == tasks.StatusRunning {
					// A queue redelivery after a lost process must preserve the interrupted attempt.
					// Any new paid call has its own identity.
					interrupted, err = w.FinishTermTask(ctx, current, nil, "worker_interrupted")
					return err
				}
				// The current chapter text, formal terms and languages are read in this short admission.
				archived, err := w.LockProject(ctx, current.ProjectID)
				if err != nil {
					return err
				}
				if archived {
					return &biz.Error{Code: biz.CodeConflict, Message: "Project is archived"}
				}
				input, err = w.TermInput(ctx, current.ProjectID)
				if err != nil {
					return err
				}
				pair, err := w.LanguagePair(ctx, current.ProjectID)
				if err != nil {
					return err
				}
				input.SourceLanguage, input.TargetLanguage = pair.Source, pair.Target
				input.ContextTerms = slices.Clone(accumulated)
				current, err = w.ClaimTermTask(ctx, current)
				claimed = err == nil
				return err
			})
			if err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if termChildInputFailure(err) {
					_, readErr := repository.Task(ctx, child.ID)
					if termMissing(readErr) {
						continue
					}
					if readErr != nil {
						return readErr
					}
					closed, closeErr := failTermChild(ctx, repository, group, child.ID)
					if closeErr != nil {
						return closeErr
					}
					if closed {
						slog.ErrorContext(ctx, "term input rejected", "task_id", child.ID, "group_id", groupID, "error", err)
					}
					continue
				}
				return err
			}
			if !claimed {
				if interrupted {
					slog.WarnContext(ctx, "term execution interrupted", "task_id", current.ID, "group_id", groupID)
				}
				continue
			}
			if len(input.Pairs) == 0 {
				// The chapter lost its saved original text after admission: a stable skip, not a failure.
				empty := TermExtractionResult{BaseID: input.Existing.BaseID, Proposals: []ProposedTerm{}}
				receipt, cancel := taskReceiptContext(ctx)
				err = repository.Within(receipt, func(w TermTaskWriter) error {
					_, err := w.FinishTermTask(receipt, current, &empty, biz.ReasonNoSavedOriginalText)
					return err
				})
				cancel()
				if termMissing(err) {
					_, readErr := repository.Task(ctx, current.ID)
					if termMissing(readErr) {
						continue
					}
					if readErr != nil {
						return readErr
					}
				}
				if err != nil {
					return err
				}
				continue
			}
			result, modelErr := s.extractFrozen(ctx, input)
			if ctx.Err() != nil && modelErr != nil {
				return ctx.Err()
			}
			failure := ""
			var answer *TermExtractionResult
			if modelErr != nil {
				failure = biz.ReasonTermExtractionFailed
				var problem *biz.Error
				if errors.As(modelErr, &problem) && problem.Reason != "" {
					failure = problem.Reason
				}
			} else {
				answer = &result
			}
			receipt, cancel := taskReceiptContext(ctx)
			closed := false
			err = repository.Within(receipt, func(w TermTaskWriter) error {
				var err error
				closed, err = w.FinishTermTask(receipt, current, answer, failure)
				return err
			})
			cancel()
			if termMissing(err) {
				_, readErr := repository.Task(ctx, current.ID)
				if termMissing(readErr) {
					continue
				}
				if readErr != nil {
					return readErr
				}
			}
			if err != nil {
				return err
			}
			if closed && modelErr != nil {
				slog.ErrorContext(ctx, "term extraction failed", "task_id", current.ID, "group_id", groupID,
					"project_id", current.ProjectID, "reason", failure, "error", modelErr)
			}
			if answer != nil {
				// Only a receipt that actually committed as succeeded contributes dedup context, so a
				// late answer for a chapter cancelled meanwhile cannot reach later chapters.
				stored, err := repository.Task(ctx, current.ID)
				if termMissing(err) {
					continue
				}
				if err != nil {
					return err
				}
				if stored.Status == tasks.StatusSucceeded && stored.Result != nil {
					accumulated = append(accumulated, stored.Result.Proposals...)
				}
			}
		}
		return nil
	})
	// Only disappearance of the group itself retires the queued operation.
	if termMissing(err) {
		receipt, cancel := taskReceiptContext(ctx)
		defer cancel()
		_, _, readErr := s.repository.Group(receipt, groupID)
		if termMissing(readErr) {
			return nil
		}
		if readErr != nil {
			return readErr
		}
	}
	return err
}

func (s *TermTaskService) Change(ctx context.Context, actor biz.Actor, id int64, retry bool) (TermTask, error) {
	if retry {
		ids, _, err := s.RetryBatch(ctx, actor, []int64{id}, tasks.Record{})
		if err != nil {
			return TermTask{}, err
		}
		return s.repository.Task(ctx, ids[0])
	}
	var value TermTask
	err := s.repository.Within(ctx, func(w TermTaskWriter) error {
		current, err := w.LockTermTask(ctx, id)
		if err != nil {
			return err
		}
		if err := current.CheckCancel(actor); err != nil {
			return err
		}
		value, err = w.CancelTermTask(ctx, current)
		if err != nil {
			return err
		}
		return nil
	})
	return value, err
}

// FailGroup closes exhausted infrastructure recovery, never a successful/paid receipt.
// The execution lock prevents a duplicate queue job from being marked failed while it runs.
func (s *TermTaskService) FailGroup(ctx context.Context, groupID int64) error {
	return s.repository.Execution(ctx, groupID, func(repository TermTaskRepository) error {
		return repository.Within(ctx, func(w TermTaskWriter) error {
			if _, err := w.LockGroup(ctx, groupID); err != nil {
				return err
			}
			return w.FailTermGroup(ctx, groupID)
		})
	})
}

// extractFrozen executes exactly the accepted input: no live reads and no cache writes.
func (s *TermTaskService) extractFrozen(ctx context.Context, input TermExtractionInput) (TermExtractionResult, error) {
	out := TermExtractionResult{BaseID: input.Existing.BaseID, Proposals: []ProposedTerm{}, Added: AddedTerms{Terms: []terminology.Term{}}, Conflicts: []terminology.Conflict{}}
	if s.extractor == nil {
		return out, &biz.Error{Code: biz.CodeUnavailable, Reason: biz.ReasonTermExtractionNotConfigured, Message: "Term extraction model is not configured"}
	}
	modelCtx, cancel := context.WithTimeout(ctx, termExtractionTimeout)
	defer cancel()
	proposed, _, err := s.extractor.ExtractTerms(modelCtx, cloneTermTaskInput(input))
	if err != nil {
		reason := biz.ReasonTermExtractionFailed
		if errors.Is(err, context.DeadlineExceeded) {
			reason = biz.ReasonTermExtractionTimedOut
		} else if errors.Is(err, ErrInvalidModelOutput) {
			reason = biz.ReasonTermExtractionInvalidResult
		}
		return out, &biz.Error{Code: biz.CodeUnavailable, Reason: reason, Message: "Term extraction failed; retry explicitly", Cause: err}
	}
	valid, err := ValidateProposedTerms(proposed, input)
	if err != nil {
		return out, &biz.Error{Code: biz.CodeUnavailable, Reason: biz.ReasonTermExtractionInvalidResult, Message: "Invalid term extraction result; nothing was written", Cause: err}
	}
	out.Proposals, out.Filtered, out.Existed = valid.Proposals, valid.Filtered, valid.Existed
	return out, nil
}

func cloneTermTaskInput(input TermExtractionInput) TermExtractionInput {
	input.Pairs = slices.Clone(input.Pairs)
	input.Existing.Terms = slices.Clone(input.Existing.Terms)
	input.ContextTerms = slices.Clone(input.ContextTerms)
	return input
}

func termMissing(err error) bool {
	var failure *biz.Error
	return errors.As(err, &failure) && failure.Code == biz.CodeNotFound
}
func termChildInputFailure(err error) bool {
	var failure *biz.Error
	return errors.As(err, &failure) && (failure.Code == biz.CodeInvalid || failure.Code == biz.CodeConflict || failure.Code == biz.CodeNotFound)
}

// Input rejection settles only this chapter, after the failed read transaction rolled back.
func failTermChild(ctx context.Context, repository TermTaskRepository, group TermTaskGroup, id int64) (bool, error) {
	closed := false
	receipt, cancel := taskReceiptContext(ctx)
	defer cancel()
	err := repository.Within(receipt, func(w TermTaskWriter) error {
		parent, err := w.LockGroup(receipt, group.ID)
		if err != nil || parent.Cancelled {
			return err
		}
		current, err := w.LockTermTask(receipt, id)
		if err != nil {
			return err
		}
		if current.Status != tasks.StatusQueued && current.Status != tasks.StatusRunning {
			return nil
		}
		if current.Status == tasks.StatusQueued {
			current, err = w.ClaimTermTask(receipt, current)
			if err != nil {
				return err
			}
		}
		closed, err = w.FinishTermTask(receipt, current, nil, "input_unavailable")
		return err
	})
	if termMissing(err) {
		_, readErr := repository.Task(receipt, id)
		if termMissing(readErr) {
			return false, nil
		}
		if readErr != nil {
			return false, readErr
		}
	}
	return closed, err
}
