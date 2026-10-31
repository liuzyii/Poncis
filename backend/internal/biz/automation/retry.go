package automation

import (
	"context"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/tasks"
)

// Retry batches are ordinary new admissions: one fresh target set, one group and independent page jobs.
// The previous receipts and successful pages are untouched, and each retry reads current saved data.
func (s *Service) RetryAnalysisBatch(ctx context.Context, actor biz.Actor, ids []int64, record tasks.Admission) ([]int64, int64, error) {
	var out []int64
	var groupID int64
	if len(ids) == 0 {
		return nil, 0, &biz.Error{Code: biz.CodeInvalid, Message: "Invalid retry request"}
	}
	err := s.repository.Within(ctx, func(w Writer) error {
		record.Kind, record.ActorID = tasks.KindAnalysis, actor.ID
		var projectID int64
		record.Drafts = make([]tasks.Draft, 0, len(ids))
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
			sources, err := w.LiveSources(ctx, state.Page.ID)
			if err != nil {
				return err
			}
			if err = validateAnalysisPage(state, sources); err != nil {
				return err
			}
			record.Drafts = append(record.Drafts, tasks.Draft{ProjectID: current.ProjectID, PageID: current.PageID})
		}
		var receipts []tasks.Metadata
		var err error
		groupID, receipts, err = w.Admit(ctx, record)
		if err != nil {
			return err
		}
		out = taskIDs(receipts)
		return w.EnqueueTaskBatch(ctx, out)
	})
	return out, groupID, err
}

func (s *Service) RetryPrefillBatch(ctx context.Context, actor biz.Actor, ids []int64, record tasks.Admission) ([]int64, int64, error) {
	var out []int64
	var groupID int64
	if len(ids) == 0 {
		return nil, 0, &biz.Error{Code: biz.CodeInvalid, Message: "Invalid retry request"}
	}
	err := s.repository.Within(ctx, func(w Writer) error {
		record.Kind, record.ActorID = tasks.KindPrefill, actor.ID
		var projectID int64
		record.Drafts = make([]tasks.Draft, 0, len(ids))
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
			record.Drafts = append(record.Drafts, tasks.Draft{ProjectID: current.ProjectID, PageID: current.PageID})
		}
		var receipts []tasks.Metadata
		var err error
		groupID, receipts, err = w.Admit(ctx, record)
		if err != nil {
			return err
		}
		out = taskIDs(receipts)
		return w.EnqueueTaskBatch(ctx, out)
	})
	return out, groupID, err
}

func taskIDs(receipts []tasks.Metadata) []int64 {
	ids := make([]int64, len(receipts))
	for i, receipt := range receipts {
		ids[i] = receipt.ID
	}
	return ids
}
