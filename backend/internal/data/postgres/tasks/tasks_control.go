package tasks

import (
	"context"
	"strconv"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"entgo.io/ent/dialect/sql/sqljson"
	"github.com/riverqueue/river"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/delivery"
	"poncis/backend/internal/biz/tasks"
	"poncis/backend/internal/data/postgres"
	entasset "poncis/backend/internal/data/postgres/ent/asset"
	enttask "poncis/backend/internal/data/postgres/ent/task"
	enttaskitem "poncis/backend/internal/data/postgres/ent/taskitem"
	entworkrun "poncis/backend/internal/data/postgres/ent/workrun"
	queuedata "poncis/backend/internal/data/queue"
)

// The queue table is managed by River, so its identifiers are builder constants.
const (
	riverJobTable = "river_job"
	riverJobKind  = "kind"
	riverJobArgs  = "args"
)

type lockedRun struct {
	id, actor int64
	kind      string
	stopped   bool
	targets   []tasks.Target
	ids       []int64
	counts    tasks.Counts
}

// lockedGroupQuery locks one work run row for a control action.
func lockedGroupQuery(id int64) *entsql.Selector {
	run := postgres.Table(entworkrun.Table, "r")
	return entsql.Dialect(dialect.Postgres).Select(run.C(entworkrun.FieldID), run.C(entworkrun.FieldInitiatedBy),
		run.C(entworkrun.FieldKind), run.C(entworkrun.FieldCancelled)).From(run).
		Where(entsql.EQ(run.C(entworkrun.FieldID), id)).ForUpdate()
}

// lockWorkRun locks the run followed by its execution tasks. Task items stay
// the authority for membership; a missing task keeps its frozen cancelled slot.
func lockWorkRun(ctx context.Context, tx postgres.Tx, access tasks.Access, id int64) (lockedRun, error) {
	type row struct {
		ID          int64  `db:"id"`
		InitiatedBy int64  `db:"initiated_by"`
		Kind        string `db:"kind"`
		Stopped     bool   `db:"cancelled"`
	}
	value := lockedRun{}
	receipt, err := postgres.EntOne[row](ctx, tx, lockedGroupQuery(id))
	if err != nil {
		return value, err
	}
	value.id, value.actor, value.kind, value.stopped = receipt.ID, receipt.InitiatedBy, receipt.Kind, receipt.Stopped
	if !(tasks.Base{InitiatedBy: value.actor}).OwnedBy(access.Actor) {
		return value, &biz.Error{Code: biz.CodeForbidden, Message: "Permission denied"}
	}
	item := postgres.Table(enttaskitem.Table, "i")
	items, err := postgres.EntMany[struct {
		TaskID      int64  `db:"task_id"`
		ProjectID   int64  `db:"project_id"`
		PageID      *int64 `db:"page_id"`
		DisplayName string `db:"display_name"`
		Ordinal     int    `db:"ordinal"`
	}](ctx, tx, entsql.Dialect(dialect.Postgres).Select(item.C(enttaskitem.FieldTaskID), item.C(enttaskitem.FieldProjectID),
		item.C(enttaskitem.FieldPageID), item.C(enttaskitem.FieldDisplayName), item.C(enttaskitem.FieldOrdinal)).
		From(item).Where(entsql.EQ(item.C(enttaskitem.FieldRunID), id)).OrderBy(item.C(enttaskitem.FieldOrdinal)))
	if err != nil {
		return value, err
	}
	for _, entry := range items {
		target := tasks.Target{TaskID: entry.TaskID, ProjectID: entry.ProjectID, Name: entry.DisplayName}
		if entry.PageID != nil {
			target.PageID = *entry.PageID
		}
		if !access.Projects[target.ProjectID].Read {
			return value, &biz.Error{Code: biz.CodeForbidden, Message: "Permission denied"}
		}
		value.targets = append(value.targets, target)
		value.ids = append(value.ids, entry.TaskID)
	}
	rows, err := postgres.ORM(tx).Task.Query().Where(enttask.RunIDEQ(id)).Order(enttask.ByID()).ForUpdate().All(ctx)
	if err != nil {
		return value, err
	}
	status := make(map[int64]string, len(rows))
	for _, task := range rows {
		status[task.ID] = task.Status
	}
	value.counts.Total = len(value.targets)
	for _, target := range value.targets {
		switch status[target.TaskID] {
		case tasks.StatusQueued:
			value.counts.Queued++
		case tasks.StatusRunning:
			value.counts.Running++
		case tasks.StatusSucceeded:
			value.counts.Succeeded++
		case tasks.StatusFailed:
			value.counts.Failed++
		default:
			value.counts.Cancelled++
		}
	}
	if _, err := taskModel(tasks.Metadata{Kind: value.kind}, ""); err != nil {
		return value, err
	}
	return value, nil
}

// groupIDQuery resolves the owning run for one concrete task.
func groupIDQuery(kind string, id int64) *entsql.Selector {
	task := postgres.Table(enttask.Table, "t")
	run := postgres.Table(entworkrun.Table, "r")
	return entsql.Dialect(dialect.Postgres).Select(run.C(entworkrun.FieldID)).From(task).
		Join(run).On(task.C(enttask.FieldRunID), run.C(entworkrun.FieldID)).
		Where(entsql.And(entsql.EQ(task.C(enttask.FieldID), id), entsql.EQ(run.C(entworkrun.FieldKind), kind)))
}

func (r *TaskRepository) GroupIDForTask(ctx context.Context, kind string, id int64) (int64, error) {
	row, err := postgres.EntOne[struct {
		ID int64 `db:"id"`
	}](ctx, r.db, groupIDQuery(kind, id))
	if err != nil {
		return 0, postgres.StorageError(err)
	}
	return row.ID, nil
}

func (r *TaskRepository) CancelGroup(ctx context.Context, access tasks.Access, id int64) error {
	return postgres.StorageError(postgres.InTx(ctx, r.pool, func(tx postgres.Tx) error {
		value, err := lockWorkRun(ctx, tx, access, id)
		if err != nil {
			return err
		}
		if tasks.State(value.counts) != tasks.StatusRunning {
			return &biz.Error{Code: biz.CodeConflict, Message: "Only running tasks can be cancelled"}
		}
		projectIDs := make([]int64, len(value.targets))
		for i, target := range value.targets {
			projectIDs[i] = target.ProjectID
		}
		actions, err := tasks.GroupActions(taskModel, access,
			tasks.Group{Kind: value.kind, InitiatedBy: value.actor, Counts: value.counts, Status: tasks.State(value.counts)},
			tasks.GroupFacts{ProjectIDs: projectIDs, Stopped: value.stopped})
		if err != nil {
			return err
		}
		if !actions.CanCancel {
			return &biz.Error{Code: biz.CodeForbidden, Message: "Permission denied"}
		}
		if value.kind == tasks.KindExport {
			if err = r.retireGroupExports(ctx, tx, value, false); err != nil {
				return err
			}
		}
		if _, err = postgres.ORM(tx).Task.Update().
			Where(enttask.RunIDEQ(id), enttask.StatusIn(tasks.StatusQueued, tasks.StatusRunning)).
			SetStatus(tasks.StatusCancelled).
			Modify(MarkFinished).
			Save(ctx); err != nil {
			return err
		}
		if _, err = postgres.ORM(tx).WorkRun.Update().Where(entworkrun.IDEQ(id)).SetCancelled(true).Save(ctx); err != nil {
			return err
		}
		return nil
	}))
}

func (r *TaskRepository) DeleteGroup(ctx context.Context, access tasks.Access, id int64) error {
	return postgres.StorageError(postgres.InTx(ctx, r.pool, func(tx postgres.Tx) error {
		value, err := lockWorkRun(ctx, tx, access, id)
		if err != nil {
			return err
		}
		if value.counts.Running > 0 {
			return &biz.Error{Code: biz.CodeConflict, Message: "Running tasks cannot be deleted"}
		}
		if value.kind == tasks.KindExport {
			if err = r.retireGroupExports(ctx, tx, value, true); err != nil {
				return err
			}
		}
		queue := entsql.Dialect(dialect.Postgres).Delete(riverJobTable).Where(entsql.Or(
			entsql.And(entsql.EQ(riverJobKind, (queuedata.TaskArgs{}).Kind()), riverTaskReceipts(value.ids)),
			entsql.And(entsql.EQ(riverJobKind, (queuedata.TermTasksArgs{}).Kind()), riverGroupReceipt(id)),
		))
		if _, err = postgres.EntExec(ctx, tx, queue); err != nil {
			return err
		}
		if _, err = postgres.ORM(tx).Task.Delete().
			Where(enttask.RunIDEQ(id)).
			Exec(ctx); err != nil {
			return err
		}
		if _, err = postgres.ORM(tx).WorkRun.Delete().Where(entworkrun.IDEQ(id)).Exec(ctx); err != nil {
			return err
		}
		return nil
	}))
}

// riverTaskReceipts matches the decimal task identity River stores in job args.
func riverTaskReceipts(ids []int64) *entsql.Predicate {
	if len(ids) == 0 {
		return entsql.False()
	}
	receipts := make([]*entsql.Predicate, len(ids))
	for i, id := range ids {
		receipts[i] = postgres.Compare(taskJobArgument("task_id"), entsql.OpEQ, id)
	}
	return entsql.Or(receipts...)
}

func riverGroupReceipt(id int64) *entsql.Predicate {
	return postgres.Compare(taskJobArgument("group_id"), entsql.OpEQ, id)
}

func taskJobArgument(path string) entsql.Querier {
	return postgres.BigInt(sqljson.ValuePath(riverJobArgs, sqljson.Path(path), sqljson.Unquote(true)))
}

// exportArtifactQuery reads every deleted export's durable artifact and frozen
// output location in project/format order, matching the retirement loop.
func exportArtifactQuery(ids []int64) *entsql.Selector {
	chapter := postgres.Table(enttask.Table, "t")
	run := postgres.Table(entworkrun.Table, "r")
	export := postgres.Table("export_run", "e")
	stored := postgres.Table(entasset.Table, "a")
	query := entsql.Dialect(dialect.Postgres).Select().From(chapter)
	query.Join(run).On(chapter.C(enttask.FieldRunID), run.C(entworkrun.FieldID))
	query.Join(export).On(export.C("run_id"), run.C(entworkrun.FieldID))
	query.LeftJoin(stored).OnP(entsql.And(
		entsql.ColumnsEQ(stored.C(entasset.FieldID), export.C("artifact_asset_id")),
		entsql.ColumnsEQ(stored.C(entasset.FieldProjectID), run.C(entworkrun.FieldProjectID)),
	))
	query.AppendSelect(chapter.C(enttask.FieldID), run.C(entworkrun.FieldProjectID))
	query.AppendSelectAs(export.C("format"), "format")
	query.AppendSelectAs(export.C("artifact_asset_id"), "asset_id")
	query.AppendSelectExprAs(postgres.Column(export.C("output_path")), "output_path")
	query.AppendSelect(stored.C(entasset.FieldPath))
	receipts := make([]any, len(ids))
	for i, id := range ids {
		receipts[i] = id
	}
	query.Where(entsql.In(chapter.C(enttask.FieldID), receipts...))
	query.OrderBy(run.C(entworkrun.FieldProjectID), export.C("format"), chapter.C(enttask.FieldID))
	return query
}

// Cleanup keeps its own durable path after the task disappears. The execution
// fence also covers a cancelled export still finishing an external storage call.
func (r *TaskRepository) retireGroupExports(ctx context.Context, tx postgres.Tx, value lockedRun, deleting bool) error {
	type artifact struct {
		ID         int64   `db:"id"`
		ProjectID  int64   `db:"project_id"`
		Format     string  `db:"format"`
		AssetID    *int64  `db:"asset_id"`
		OutputPath string  `db:"output_path"`
		Path       *string `db:"path"`
	}
	rows, err := postgres.EntMany[artifact](ctx, tx, exportArtifactQuery(value.ids))
	if err != nil {
		return err
	}
	for _, row := range rows {
		if deleting {
			key := "export-execution:" + strconv.FormatInt(row.ProjectID, 10) + ":" + row.Format
			locked, err := postgres.Eval[bool](ctx, tx, postgres.Call(postgres.TryAdvisoryTransactionLock,
				postgres.Call(postgres.HashTextExtended, key, int64(0))))
			if err != nil {
				return err
			}
			if !locked {
				return &biz.Error{Code: biz.CodeConflict, Message: "Export is still stopping; try again shortly"}
			}
		}
		var location delivery.ObjectRef
		if row.Path != nil {
			location.Path = *row.Path
			if row.AssetID != nil {
				if _, err = postgres.ORM(tx).Asset.UpdateOneID(*row.AssetID).SetStatus("archived").Save(ctx); err != nil {
					return err
				}
			}
		} else {
			location.Path = row.OutputPath
		}

		if location.Path == "" {
			continue
		}
		if !location.Valid() {
			return postgres.ErrInvalid("Invalid export output path")
		}
		if r.queue == nil {
			return postgres.ErrInvalid("Export cleanup queue is unavailable")
		}
		if _, err = r.queue.InsertTx(ctx, tx, queuedata.ExportCleanupArgs{TaskID: row.ID, Location: location}, &river.InsertOpts{MaxAttempts: 10, ScheduledAt: time.Now().UTC().Add(delivery.ExportCleanupDelay)}); err != nil {
			return err
		}
	}
	return nil
}
