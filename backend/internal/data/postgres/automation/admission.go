package automation

import (
	"context"
	"poncis/backend/internal/biz/tasks"
	tasksdata "poncis/backend/internal/data/postgres/tasks"
)

func (w *automationWriter) Admit(ctx context.Context, admission tasks.Admission) (int64, []tasks.Metadata, error) {
	return tasksdata.Admit(ctx, w.tx, admission)
}
