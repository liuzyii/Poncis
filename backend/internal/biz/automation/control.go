package automation

import (
	"context"

	"poncis/backend/internal/biz"
)

// Retry admits one failed task again. Only its initiator, or an administrator, may ask for it, and
// only a failed task is retryable: the locked row decides both.
func (s *Service) Retry(ctx context.Context, actor biz.Actor, id int64) (PrefillTask, error) {
	var value PrefillTask
	err := s.repository.Within(ctx, actor.ID, func(w Writer) error {
		current, err := w.LockTask(ctx, id)
		if err != nil {
			return err
		}
		if current.InitiatedBy != actor.ID && !actor.Admin {
			return &biz.Error{Code: biz.CodeForbidden, Message: "Permission denied"}
		}
		if current.Status != "failed" {
			return &biz.Error{Code: biz.CodeConflict, Message: "Only failed tasks can be retried"}
		}
		page, err := w.LockPage(ctx, current.FileVersionID)
		if err != nil {
			return err
		}
		if err = page.Writable(); err != nil {
			return err
		}
		value, err = w.RetryTask(ctx, current)
		return err
	})
	if err != nil {
		return PrefillTask{}, err
	}
	return value, nil
}

// Cancel stops one admitted prefill; a finished task refuses cancellation.
func (s *Service) Cancel(ctx context.Context, actor biz.Actor, id int64) (PrefillTask, error) {
	var value PrefillTask
	err := s.repository.Within(ctx, actor.ID, func(w Writer) error {
		current, err := w.LockTask(ctx, id)
		if err != nil {
			return err
		}
		if current.InitiatedBy != actor.ID && !actor.Admin {
			return &biz.Error{Code: biz.CodeForbidden, Message: "Permission denied"}
		}
		if current.Status == "succeeded" {
			return &biz.Error{Code: biz.CodeConflict, Message: "Task already finished"}
		}
		value, err = w.CancelTask(ctx, current)
		return err
	})
	if err != nil {
		return PrefillTask{}, err
	}
	return value, nil
}
