package tasks

import "poncis/backend/internal/biz"

// Validate checks an admitted group's shape without reading storage. The repository still checks
// that the referenced projects, pages and unbound receipts actually exist in its transaction.
func (r Record) Validate() error {
	invalid := func(message string) error { return &biz.Error{Code: biz.CodeInvalid, Message: message} }
	if r.ActorID <= 0 || len(r.Targets) == 0 {
		return invalid("Task group requires an actor and targets")
	}
	switch r.Kind {
	case KindAnalysis, KindPrefill, KindTerms, KindExport:
	default:
		return invalid("Unknown task kind")
	}
	switch r.Scope {
	case "project_set":
		if r.Kind != KindTerms || r.ProjectSetID <= 0 || r.ProjectID != 0 || r.PageID != 0 {
			return invalid("Invalid project set task scope")
		}
	case "project":
		if r.ProjectID <= 0 || r.PageID != 0 {
			return invalid("Invalid project task scope")
		}
	case "page":
		if r.ProjectID <= 0 || r.PageID <= 0 || r.Kind == KindTerms {
			return invalid("Invalid page task scope")
		}
	default:
		return invalid("Unknown task scope")
	}
	seen := make(map[int64]bool, len(r.Targets))
	for _, target := range r.Targets {
		if target.TaskID <= 0 || seen[target.TaskID] {
			return invalid("Task targets must have distinct receipt IDs")
		}
		seen[target.TaskID] = true
		if (r.Kind == KindAnalysis || r.Kind == KindPrefill) && (target.ProjectID <= 0 || target.PageID <= 0) {
			return invalid("Page task target requires project and page")
		}
		if target.ProjectID <= 0 || (r.Scope != "project_set" && target.ProjectID != r.ProjectID) ||
			(r.Scope == "page" && target.PageID != r.PageID) || (r.Kind == KindTerms && target.PageID != 0) {
			return invalid("Task targets do not match the group scope")
		}
	}
	return nil
}
