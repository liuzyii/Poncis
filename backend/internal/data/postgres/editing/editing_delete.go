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
	queuedata "poncis/backend/internal/data/queue"
)

// DeletePage removes the page's bound tasks and queue jobs, then lets the foreign keys cascade
// through sources, saved texts and comments. Shared terms and uploaded assets belong to wider
// scopes and remain. The caller holds the chapter and page locks throughout this cleanup.
func (w *documentWriter) DeletePage(ctx context.Context, value editing.Page) error {
	client := postgres.ORM(w.tx)
	taskTable := postgres.Table(task.Table, "t")
	itemTable := postgres.Table("task_item", "i")
	runTable := postgres.Table("work_run", "r")
	taskRows, err := postgres.EntMany[struct {
		ID int64 `db:"id"`
	}](ctx, w.tx, entsql.Dialect(dialect.Postgres).Select(taskTable.C(task.FieldID)).From(taskTable).
		Join(itemTable).OnP(entsql.ColumnsEQ(itemTable.C("task_id"), taskTable.C(task.FieldID))).
		Join(runTable).OnP(entsql.ColumnsEQ(runTable.C("id"), taskTable.C(task.FieldRunID))).
		Where(entsql.And(entsql.EQ(itemTable.C("page_id"), value.ID),
			entsql.In(runTable.C("kind"), tasks.KindAnalysis, tasks.KindPrefill))))
	if err != nil {
		return err
	}
	taskIDs := make([]int64, len(taskRows))
	for i, row := range taskRows {
		taskIDs[i] = row.ID
	}
	if len(taskIDs) > 0 {
		if _, err := client.Task.Delete().Where(task.IDIn(taskIDs...)).Exec(ctx); err != nil {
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
