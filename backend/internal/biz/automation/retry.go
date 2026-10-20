package automation

import (
	"context"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/tasks"
)

// Retry batches are ordinary new admissions: one fresh target set, one group and independent page jobs.
// The previous receipts and successful pages are untouched, and each retry reads current saved data.
func (s *Service) RetryAnalysisBatch(ctx context.Context, actor biz.Actor, ids []int64, record tasks.Record) ([]int64, int64, error) {
	var out []int64
	var groupID int64
	if len(ids) == 0 {
		return nil, 0, &biz.Error{Code: biz.CodeInvalid, Message: "Invalid retry request"}
	}
	err := s.repository.Within(ctx, actor.ID, func(w Writer) error {
		first, err := w.LockAnalysis(ctx, ids[0])
		if err != nil {
			return err
		}
		if record.Scope == "" {
			record.Scope = first.Scope
			if record.Scope == "" {
				record.Scope = "page"
			}
			record.ProjectID = first.ProjectID
			if record.Scope == "page" {
				record.PageID = first.PageID
			}
		}
		record.Kind, record.ActorID, record.Mode = tasks.KindAnalysis, actor.ID, "text"
		record.RetryCount = first.RetryCount + 1
		out = make([]int64, 0, len(ids))
		targets := make([]tasks.Target, 0, len(ids))
		for _, id := range ids {
			current, err := w.LockAnalysis(ctx, id)
			if err != nil {
				return err
			}
			if err = current.Base.CheckRetry(actor); err != nil {
				return err
			}
			if current.ProjectID != first.ProjectID {
				return &biz.Error{Code: biz.CodeInvalid, Message: "Retry batch cannot mix inputs"}
			}
			// The retry reads the page again, so only its current writability is checked here.
			pages, err := w.Pages(ctx, current.ProjectID, &current.PageID)
			if err != nil {
				return err
			}
			found := false
			for _, value := range pages {
				if value.ID == current.PageID {
					found = true
					break
				}
			}
			if !found {
				return &biz.Error{Code: biz.CodeNotFound, Message: "Resource not found"}
			}
			state, err := w.LockPage(ctx, current.PageID)
			if err != nil {
				return err
			}
			if state.Page.ID != current.PageID || state.Page.ProjectID != current.ProjectID {
				return &biz.Error{Code: biz.CodeNotFound, Message: "Resource not found"}
			}
			if err = validateAnalysisPage(state); err != nil {
				return err
			}
			current.InitiatedBy, current.Mode = actor.ID, "text"
			value, err := w.ChangeAnalysis(ctx, current, true)
			if err != nil {
				return err
			}
			out = append(out, value.ID)
			targets = append(targets, tasks.Target{TaskID: value.ID, ProjectID: current.ProjectID, PageID: current.PageID, Name: state.Page.DisplayName})
			if err = w.EnqueueAnalysis(ctx, value.ID); err != nil {
				return err
			}
		}
		record.Targets = targets
		groupID, err = w.RecordWorkRun(ctx, record)
		return err
	})
	return out, groupID, err
}

func (s *Service) RetryPrefillBatch(ctx context.Context, actor biz.Actor, ids []int64, record tasks.Record) ([]int64, int64, error) {
	var out []int64
	var groupID int64
	if len(ids) == 0 {
		return nil, 0, &biz.Error{Code: biz.CodeInvalid, Message: "Invalid retry request"}
	}
	err := s.repository.Within(ctx, actor.ID, func(w Writer) error {
		first, err := w.LockTask(ctx, ids[0])
		if err != nil {
			return err
		}
		if record.Scope == "" {
			record.Scope = first.Scope
			if record.Scope == "" {
				record.Scope = "page"
			}
			record.ProjectID = first.ProjectID
			if record.Scope == "page" {
				page, err := w.LockPage(ctx, first.PageID)
				if err != nil {
					return err
				}
				record.PageID = page.Page.ID
			}
		}
		record.Kind, record.ActorID = tasks.KindPrefill, actor.ID
		record.RetryCount = first.RetryCount + 1
		out = []int64{}
		targets := make([]tasks.Target, 0, len(ids))
		for _, id := range ids {
			current, err := w.LockTask(ctx, id)
			if err != nil {
				return err
			}
			if err = current.Base.CheckRetry(actor); err != nil {
				return err
			}
			if current.ProjectID != first.ProjectID {
				return &biz.Error{Code: biz.CodeInvalid, Message: "Retry batch cannot cross projects"}
			}
			page, err := w.LockPage(ctx, current.PageID)
			if err != nil {
				return err
			}
			if err = page.Writable(); err != nil {
				return err
			}
			current.InitiatedBy = actor.ID
			value, err := w.RetryTask(ctx, current)
			if err != nil {
				return err
			}
			out = append(out, value.ID)
			targets = append(targets, tasks.Target{TaskID: value.ID, ProjectID: current.ProjectID, PageID: current.PageID, Name: page.Page.DisplayName})
			if err = w.EnqueueTask(ctx, value.ID); err != nil {
				return err
			}
		}
		record.Targets = targets
		groupID, err = w.RecordWorkRun(ctx, record)
		return err
	})
	return out, groupID, err
}
