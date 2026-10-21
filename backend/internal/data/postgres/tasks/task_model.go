package tasks

import (
	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/automation"
	"poncis/backend/internal/biz/delivery"
	"poncis/backend/internal/biz/tasks"
)

// taskModel is the single reconstruction boundary for heterogeneous task reads.
// Once restored, business rules dispatch through the concrete Task interface.
func taskModel(base tasks.Metadata, scope string) (tasks.Task, error) {
	switch base.Kind {
	case tasks.KindAnalysis:
		return automation.AnalysisTask{Base: base, Scope: scope}, nil
	case tasks.KindPrefill:
		return automation.PrefillTask{Base: base, Scope: scope}, nil
	case tasks.KindTerms:
		return automation.TermTask{Base: base}, nil
	case tasks.KindExport:
		return delivery.ExportTask{Base: base}, nil
	default:
		return nil, &biz.Error{Code: biz.CodeInvalid, Message: "Unknown task kind"}
	}
}
