package data

import (
	"context"
	"strconv"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"entgo.io/ent/dialect/sql/sqljson"

	"poncis/backend/internal/biz/editing"
	"poncis/backend/internal/biz/tasks"
	"poncis/backend/internal/data/ent/comment"
	"poncis/backend/internal/data/ent/proof"
	"poncis/backend/internal/data/ent/source"
	"poncis/backend/internal/data/ent/task"
	"poncis/backend/internal/data/ent/translation"
	"poncis/backend/internal/data/postgres"
)

// DeletePage removes the complete document aggregate explicitly: shared terms and uploaded assets
// belong to wider scopes and are retained; the removed page is the only row that referenced its
// image. The caller holds the chapter and page locks, so page writes cannot race this cleanup.
func (w *documentWriter) DeletePage(ctx context.Context, value editing.Page) error {
	client := postgres.ORM(w.tx)
	sources, err := client.Source.Query().Where(source.PageIDEQ(value.ID)).IDs(ctx)
	if err != nil {
		return err
	}
	translations, err := client.Translation.Query().Where(translation.SourceIDIn(sources...)).IDs(ctx)
	if err != nil {
		return err
	}
	comments, err := client.Comment.Query().Where(comment.SourceIDIn(sources...)).IDs(ctx)
	if err != nil {
		return err
	}
	proofs, err := client.Proof.Query().Where(proof.SourceIDIn(sources...)).IDs(ctx)
	if err != nil {
		return err
	}
	taskTable := dataTable(task.Table, "t")
	itemTable := dataTable("task_item", "i")
	runTable := dataTable("work_run", "r")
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
	steps := []func() error{
		// Saved texts are the history itself; removing the page removes every record of its sources.
		func() error {
			_, err := client.Translation.Delete().Where(translation.IDIn(translations...)).Exec(ctx)
			return err
		},
		func() error { _, err := client.Comment.Delete().Where(comment.IDIn(comments...)).Exec(ctx); return err },
		func() error { _, err := client.Proof.Delete().Where(proof.IDIn(proofs...)).Exec(ctx); return err },
		func() error { _, err := client.Source.Delete().Where(source.IDIn(sources...)).Exec(ctx); return err },
		func() error {
			if len(taskIDs) == 0 {
				return nil
			}
			_, err := client.Task.Delete().Where(task.IDIn(taskIDs...)).Exec(ctx)
			return err
		},
		func() error { return w.deleteDocumentJobs(ctx, taskIDs) },
		func() error { return client.Page.DeleteOneID(value.ID).Exec(ctx) },
	}
	for _, step := range steps {
		if err := step(); err != nil {
			return err
		}
	}
	return nil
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
		entsql.EQ("kind", (TaskArgs{}).Kind()),
		sqljson.ValueIn("args", keys, sqljson.Path("task_id")),
	))
	_, err := postgres.EntExec(ctx, w.tx, query)
	return err
}
