package automation

import (
	"context"
	"errors"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/tasks"
)

// Retry admits one failed task again. Only its initiator, or an administrator, may ask for it, and
// only a failed task is retryable: the locked row decides both.
func (s *Service) Retry(ctx context.Context, actor biz.Actor, id int64) (PrefillTask, error) {
	ids, _, err := s.RetryPrefillBatch(ctx, actor, []int64{id}, tasks.Admission{})
	if err != nil {
		return PrefillTask{}, err
	}
	return s.repository.Task(ctx, ids[0])
}

// Cancel stops one admitted prefill; a finished task refuses cancellation.
func (s *Service) Cancel(ctx context.Context, actor biz.Actor, id int64) (PrefillTask, error) {
	var value PrefillTask
	err := s.repository.Within(ctx, func(w Writer) error {
		current, err := w.LockTask(ctx, id)
		if err != nil {
			return err
		}
		if err = current.Base.CheckCancel(actor); err != nil {
			return err
		}
		value, err = w.CancelTask(ctx, current)
		return err
	})
	if err != nil {
		return PrefillTask{}, err
	}
	return value, nil
}

// A lost worker closes its existing receipt. A paid retry is a separate,
// explicit admission, rather than an invisible queue redelivery of that input.
func (s *Service) RecoverInterruptedPrefill(ctx context.Context, id int64) error {
	return recoverPageExecution(ctx, id, tasks.KindPrefill, prefillExecution{s})
}
func (s *Service) RecoverInterruptedAnalysis(ctx context.Context, id int64) error {
	return recoverPageExecution(ctx, id, tasks.KindAnalysis, analysisExecution{s})
}

// Exhausted queue delivery closes its existing receipt without repeating inference.
func (s *Service) SettlePrefillFailure(ctx context.Context, id int64) error {
	current, err := s.repository.Task(ctx, id)
	var missing *biz.Error
	if errors.As(err, &missing) && missing.Code == biz.CodeNotFound {
		return nil
	}
	if err != nil {
		return err
	}
	return closePageExecution(ctx, current.Metadata(), tasks.KindPrefill, "execution_interrupted", s.repository.FailTask)
}
func (s *Service) SettleAnalysisFailure(ctx context.Context, id int64) error {
	current, err := s.repository.Analysis(ctx, id)
	var missing *biz.Error
	if errors.As(err, &missing) && missing.Code == biz.CodeNotFound {
		return nil
	}
	if err != nil {
		return err
	}
	return closePageExecution(ctx, current.Metadata(), tasks.KindAnalysis, "execution_interrupted", s.repository.FailAnalysis)
}
