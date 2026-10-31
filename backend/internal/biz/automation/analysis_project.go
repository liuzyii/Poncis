package automation

import (
	"context"
	"fmt"
	"sort"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/editing"
	"poncis/backend/internal/biz/tasks"
)

// AnalyzeProject admits every eligible current image in the chapter's canonical order. Each submission
// creates a fresh group and page jobs in the same transaction; page content is read when each job runs.
func (s *Service) AnalyzeProject(ctx context.Context, admission Admission, projectID int64) ([]int64, error) {
	if err := s.validateAnalysisAdmission(admission); err != nil {
		return nil, err
	}
	if projectID <= 0 {
		return nil, &biz.Error{Code: biz.CodeInvalid, Message: "Invalid project"}
	}
	ids := []int64{}
	drafts := []tasks.Draft{}
	err := s.repository.Within(ctx, func(w Writer) error {
		pages, err := w.Pages(ctx, projectID, nil)
		if err != nil {
			return err
		}
		if len(pages) > biz.MaxProjectPages {
			return &biz.Error{Code: biz.CodeInvalid, Reason: biz.ReasonProjectPageLimitExceeded, Message: fmt.Sprintf("Project has more than %d pages", biz.MaxProjectPages)}
		}
		states, err := lockBatchPages(ctx, w, pages)
		if err != nil {
			return err
		}
		for _, page := range pages {
			if page.Kind != "image" {
				continue
			}
			state := states[page.ID]
			if state.Page.AssetID == nil {
				continue
			}
			sources, err := w.LiveSources(ctx, state.Page.ID)
			if err != nil {
				return err
			}
			if len(sources) != 0 {
				continue
			}
			if err = validateAnalysisPage(state, sources); err != nil {
				return err
			}
			drafts = append(drafts, tasks.Draft{ProjectID: projectID, PageID: page.ID})
		}
		if len(drafts) == 0 {
			return nil
		}
		_, receipts, err := w.Admit(ctx, tasks.Admission{Kind: tasks.KindAnalysis, Scope: "project",
			ProjectID: projectID, ActorID: admission.Actor.ID, Drafts: drafts})
		if err != nil {
			return err
		}
		ids = taskIDs(receipts)

		if err = w.EnqueueTaskBatch(ctx, ids); err != nil {
			return err
		}
		if err = w.Notify(ctx, projectID, ids[0], tasks.KindAnalysis); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return ids, nil
}

// Capture locks follow resource ID order, matching terminology extraction and page writers.
// Callers still create and enqueue page jobs in the chapter's canonical display order.
func lockBatchPages(ctx context.Context, w Writer, pages []editing.Page) (map[int64]editing.PageState, error) {
	ordered := append([]editing.Page(nil), pages...)
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].ID < ordered[j].ID })
	states := make(map[int64]editing.PageState, len(ordered))
	for _, page := range ordered {
		state, err := w.LockPage(ctx, page.ID)
		if err != nil {
			return nil, err
		}
		if state.Page.ID != page.ID || state.Page.ProjectID != page.ProjectID {
			return nil, &biz.Error{Code: biz.CodeNotFound, Message: "Resource not found"}
		}
		states[page.ID] = state
	}
	return states, nil
}
