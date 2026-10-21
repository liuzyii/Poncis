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
	err := s.repository.Within(ctx, func(w Writer) error {
		record.Kind, record.ActorID = tasks.KindAnalysis, actor.ID
		var projectID int64
		out = make([]int64, 0, len(ids))
		targets := make([]tasks.Target, 0, len(ids))
		for i, id := range ids {
			current, err := w.LockAnalysis(ctx, id)
			if err != nil {
				return err
			}
			if err = current.Base.CheckRetry(actor); err != nil {
				return err
			}
			if i == 0 {
				projectID = current.ProjectID
				if record.Scope == "" {
					record.Scope = current.Scope
					if record.Scope == "" {
						record.Scope = "page"
					}
					record.ProjectID = current.ProjectID
					if record.Scope == "page" {
						record.PageID = current.PageID
					}
				}
				record.RetryCount = current.RetryCount + 1
			} else if current.ProjectID != projectID {
				return &biz.Error{Code: biz.CodeInvalid, Message: "Retry batch cannot mix inputs"}
			}
			// The locked page is authoritative; no separate page-list read is needed.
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
			value, err := w.CreateAnalysis(ctx, current.ProjectID, current.PageID, actor.ID, current.RetryCount+1)
			if err != nil {
				return err
			}
			out = append(out, value.ID)
			targets = append(targets, tasks.Target{TaskID: value.ID, ProjectID: current.ProjectID, PageID: current.PageID, Name: state.Page.DisplayName})
			if err = w.EnqueueTask(ctx, value.ID); err != nil {
				return err
			}
		}
		record.Targets = targets
		var err error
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
	err := s.repository.Within(ctx, func(w Writer) error {
		record.Kind, record.ActorID = tasks.KindPrefill, actor.ID
		var projectID int64
		out = []int64{}
		targets := make([]tasks.Target, 0, len(ids))
		for i, id := range ids {
			current, err := w.LockTask(ctx, id)
			if err != nil {
				return err
			}
			if err = current.Base.CheckRetry(actor); err != nil {
				return err
			}
			if i == 0 {
				projectID = current.ProjectID
				if record.Scope == "" {
					record.Scope = current.Scope
					if record.Scope == "" {
						record.Scope = "page"
					}
					record.ProjectID = current.ProjectID
					if record.Scope == "page" {
						record.PageID = current.PageID
					}
				}
				record.RetryCount = current.RetryCount + 1
			} else if current.ProjectID != projectID {
				return &biz.Error{Code: biz.CodeInvalid, Message: "Retry batch cannot cross projects"}
			}
			page, err := w.LockPage(ctx, current.PageID)
			if err != nil {
				return err
			}
			if err = page.Writable(); err != nil {
				return err
			}
			value, err := w.CreateTask(ctx, current.ProjectID, current.PageID, actor.ID, current.RetryCount+1)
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
		var err error
		groupID, err = w.RecordWorkRun(ctx, record)
		return err
	})
	return out, groupID, err
}
