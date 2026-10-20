package automation

import (
	"context"
	"sort"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/editing"
	"poncis/backend/internal/biz/tasks"
)

// AnalyzeProject admits every eligible current image in the chapter's canonical order. Each submission
// creates a fresh group and page jobs in the same transaction; page content is read when each job runs.
func (s *Service) AnalyzeProject(ctx context.Context, admission Admission, projectID int64, in AnalyzeProjectArguments) ([]int64, error) {
	if err := s.validateAnalysisAdmission(admission, in.Mode); err != nil {
		return nil, err
	}
	in.Mode = "text"
	if projectID <= 0 {
		return nil, &biz.Error{Code: biz.CodeInvalid, Message: "Invalid project"}
	}
	ids := []int64{}
	targets := []tasks.Target{}
	err := s.repository.Within(ctx, admission.Actor.ID, func(w Writer) error {
		pages, err := w.Pages(ctx, projectID, nil)
		if err != nil {
			return err
		}
		if len(pages) > 5000 {
			return &biz.Error{Code: biz.CodeInvalid, Reason: biz.ReasonProjectPageLimitExceeded, Message: "Project has more than 5000 pages"}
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
			if err = validateAnalysisPage(state); err != nil {
				return err
			}
			targets = append(targets, tasks.Target{TaskID: 0, ProjectID: projectID, PageID: page.ID, Name: page.DisplayName})
			call, err := w.CreateAnalysis(ctx, projectID, page.ID, admission.Actor.ID, 0)
			if err != nil {
				return err
			}
			ids = append(ids, call.ID)
			targets[len(targets)-1].TaskID = call.ID
		}
		if len(ids) == 0 {
			// Nothing eligible is a valid empty submission: no group and no queue work is created.
			return nil
		}
		if err = w.EnqueueAnalysisBatch(ctx, ids); err != nil {
			return err
		}
		if err = w.Notify(ctx, projectID, ids[0], tasks.KindAnalysis); err != nil {
			return err
		}
		_, err = w.RecordWorkRun(ctx, tasks.Record{Kind: tasks.KindAnalysis, Scope: "project", Mode: in.Mode,
			ProjectID: projectID, ActorID: admission.Actor.ID, Targets: targets})
		return err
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
