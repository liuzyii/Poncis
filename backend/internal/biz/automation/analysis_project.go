package automation

import (
	"context"
	"sort"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/editing"
)

// AnalyzeProject snapshots every eligible current image in the chapter's canonical order.
// The operation receipt and one sequential batch job commit with all page task snapshots.
func (s *Service) AnalyzeProject(ctx context.Context, admission Admission, projectID int64, key string, in AnalyzeProjectArguments) ([]int64, error) {
	if err := s.validateAnalysisAdmission(admission, in.Mode); err != nil {
		return nil, err
	}
	if projectID <= 0 {
		return nil, &biz.Error{Code: biz.CodeInvalid, Message: "Invalid project"}
	}
	ids := []int64{}
	err := s.repository.Within(ctx, admission.Actor.ID, func(w Writer) error {
		created, err := w.Operation(ctx, projectID, admission.Actor.ID, "analysis-project", key, in, func() ([]int64, error) {
			language, err := w.SourceLanguage(ctx, projectID)
			if err != nil {
				return nil, err
			}
			pages, err := w.Pages(ctx, projectID, nil)
			if err != nil {
				return nil, err
			}
			if len(pages) > 5000 {
				return nil, &biz.Error{Code: biz.CodeInvalid, Reason: biz.ReasonProjectPageLimitExceeded, Message: "Project has more than 5000 pages"}
			}
			states, err := lockBatchPages(ctx, w, pages)
			if err != nil {
				return nil, err
			}
			ids := []int64{}
			pending := false
			for _, page := range pages {
				if page.Kind != "image" || page.ActiveVersionID == nil {
					continue
				}
				state := states[page.ID]
				if state.Version.NoText || state.Version.AssetID == nil {
					continue
				}
				args := AnalyzeArguments{FileVersionID: state.Version.ID, SourceSetVersion: state.Version.SourceSetVersion, Mode: in.Mode, Overwrite: in.Overwrite}
				if err := validateAnalysisPage(state, args); err != nil {
					return nil, err
				}
				call, finished, err := captureAnalysis(ctx, w, admission.Actor.ID, state, args, language)
				if err != nil {
					return nil, err
				}
				ids = append(ids, call.ID)
				pending = pending || !finished
			}
			if pending {
				if err := w.EnqueueAnalysisBatch(ctx, ids); err != nil {
					return nil, err
				}
				if err := w.Notify(ctx, projectID, ids[0], "analysis"); err != nil {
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
	return ids, err
}

// Capture locks follow resource ID order, matching terminology extraction and page writers.
// Callers still create and enqueue snapshots in the chapter's canonical display order.
func lockBatchPages(ctx context.Context, w Writer, pages []editing.File) (map[int64]editing.PageState, error) {
	ordered := append([]editing.File(nil), pages...)
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].ID < ordered[j].ID })
	states := make(map[int64]editing.PageState, len(ordered))
	for _, page := range ordered {
		if page.ActiveVersionID == nil {
			continue
		}
		state, err := w.LockPage(ctx, *page.ActiveVersionID)
		if err != nil {
			return nil, err
		}
		if state.File.ID != page.ID || state.File.ProjectID != page.ProjectID {
			return nil, &biz.Error{Code: biz.CodeNotFound, Message: "Resource not found"}
		}
		states[page.ID] = state
	}
	return states, nil
}
