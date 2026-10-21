package automation

import (
	"context"

	"poncis/backend/internal/biz/tasks"
	tasksdata "poncis/backend/internal/data/postgres/tasks"
)

func (w *automationWriter) RecordWorkRun(ctx context.Context, record tasks.Record) (int64, error) {
	return tasksdata.Record(ctx, w.tx, record)
}
