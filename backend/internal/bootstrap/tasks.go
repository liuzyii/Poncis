package bootstrap

import (
	"context"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/automation"
	"poncis/backend/internal/biz/delivery"
	"poncis/backend/internal/biz/tasks"
)

// This adapter composes the public workflow controls; the task read model never
// owns an automation result or duplicates a concrete execution lifecycle.
type taskControls struct {
	automation *automation.Service
	exports    *delivery.ExportService
	terms      *automation.TermTaskService
}

func (c taskControls) RetryBatch(ctx context.Context, actor biz.Actor, record tasks.Record, ids []int64) (int64, error) {
	switch record.Kind {
	case tasks.KindAnalysis:
		_, groupID, err := c.automation.RetryAnalysisBatch(ctx, actor, ids, record)
		return groupID, err
	case tasks.KindPrefill:
		_, groupID, err := c.automation.RetryPrefillBatch(ctx, actor, ids, record)
		return groupID, err
	case tasks.KindTerms:
		_, groupID, err := c.terms.RetryBatch(ctx, actor, ids, record)
		return groupID, err
	case tasks.KindExport:
		if len(ids) != 1 {
			return 0, &biz.Error{Code: biz.CodeInvalid, Message: "Export retry requires one task"}
		}
		_, err := c.exports.Retry(ctx, actor, ids[0])
		return 0, err
	default:
		return 0, &biz.Error{Code: biz.CodeInvalid, Message: "Unsupported task retry"}
	}
}
