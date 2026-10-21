package editing

import (
	"context"
	"strconv"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"entgo.io/ent/dialect/sql/sqljson"

	"poncis/backend/internal/biz/editing"
	"poncis/backend/internal/biz/tasks"
	"poncis/backend/internal/data/postgres"
	"poncis/backend/internal/data/postgres/ent/task"
	tasksdata "poncis/backend/internal/data/postgres/tasks"
	queuedata "poncis/backend/internal/data/queue"
)

// DeletePage cancels active page tasks and removes queue jobs, then lets the foreign keys cascade
// through sources, saved texts and comments. Shared terms and uploaded assets belong to wider
// scopes and remain. The caller holds the chapter and page locks throughout this cleanup.
func (w *documentWriter) DeletePage(ctx context.Context, value editing.Page) error {
	client := postgres.ORM(w.tx)
	taskTable := postgres.Table(task.Table, "t")
	runTable := postgres.Table("work_run", "r")
	taskRows, err := postgres.EntMany[struct {
		ID int64 `db:"id"`
	}](ctx, w.tx, entsql.Dialect(dialect.Postgres).Select(taskTable.C(task.FieldID)).From(taskTable).
		Join(runTable).OnP(entsql.ColumnsEQ(runTable.C("id"), taskTable.C(task.FieldRunID))).
		Where(entsql.And(entsql.EQ(taskTable.C(task.FieldPageID), value.ID),
			entsql.In(runTable.C("kind"), tasks.KindAnalysis, tasks.KindPrefill))))
	if err != nil {
		return err
	}
	taskIDs := make([]int64, len(taskRows))
	for i, row := range taskRows {
		taskIDs[i] = row.ID
	}
	if len(taskIDs) > 0 {
		if err := client.Task.Update().Where(task.IDIn(taskIDs...), task.StatusIn(tasks.StatusQueued, tasks.StatusRunning)).
			SetStatus(tasks.StatusCancelled).SetSkipReason("page_deleted").Modify(tasksdata.MarkFinished).Exec(ctx); err != nil {
			return err
		}
	}
	if err := w.deleteDocumentJobs(ctx, taskIDs); err != nil {
		return err
	}
	return client.Page.DeleteOneID(value.ID).Exec(ctx)
}

// River has no generated business entity. Its JSON arguments are selected through one fixed,
// parameterized builder; no caller-provided statement or identifier enters this query.
func (w *documentWriter) deleteDocumentJobs(ctx context.Context, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	keys := make([]any, len(ids))
	for i, id := range ids {
		keys[i] = strconv.FormatInt(id, 10)
	}
	query := entsql.Dialect(dialect.Postgres).Delete("river_job").Where(entsql.And(
		entsql.EQ("kind", (queuedata.TaskArgs{}).Kind()),
		sqljson.ValueIn("args", keys, sqljson.Path("task_id")),
	))
	_, err := postgres.EntExec(ctx, w.tx, query)
	return err
}
