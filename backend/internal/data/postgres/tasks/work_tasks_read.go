package tasks

import (
	"context"
	"strconv"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/tasks"
	"poncis/backend/internal/data/postgres"
	entanalysisrun "poncis/backend/internal/data/postgres/ent/analysisrun"
	entasset "poncis/backend/internal/data/postgres/ent/asset"
	entexportrun "poncis/backend/internal/data/postgres/ent/exportrun"
	entpage "poncis/backend/internal/data/postgres/ent/page"
	entproject "poncis/backend/internal/data/postgres/ent/project"
	entprojectset "poncis/backend/internal/data/postgres/ent/projectset"
	enttask "poncis/backend/internal/data/postgres/ent/task"
	enttaskitem "poncis/backend/internal/data/postgres/ent/taskitem"
	entuser "poncis/backend/internal/data/postgres/ent/user"
	entworkrun "poncis/backend/internal/data/postgres/ent/workrun"
)

// workScopedSelector is the canonical task-center scope: one row per work_run,
// with visibility and narrowing expressed over its frozen task_items.
func workScopedSelector(teamID int64, filter tasks.Filter, id int64, visible []int64) *entsql.Selector {
	run := postgres.Table(entworkrun.Table, "r")
	work := postgres.Table(entprojectset.Table, "ps")
	project := postgres.Table(entproject.Table, "p")
	account := postgres.Table(entuser.Table, "u")
	analysis := postgres.Table(entanalysisrun.Table, "a")
	export := postgres.Table(entexportrun.Table, "e")
	query := entsql.Dialect(dialect.Postgres).Select().From(run)
	query.Join(work).On(run.C(entworkrun.FieldProjectSetID), work.C(entprojectset.FieldID))
	query.LeftJoin(project).On(run.C(entworkrun.FieldProjectID), project.C(entproject.FieldID))
	query.Join(account).On(run.C(entworkrun.FieldInitiatedBy), account.C(entuser.FieldID))
	query.LeftJoin(analysis).On(analysis.C(entanalysisrun.FieldID), run.C(entworkrun.FieldID))
	query.LeftJoin(export).On(export.C(entexportrun.FieldID), run.C(entworkrun.FieldID))
	query.AppendSelect(run.C(entworkrun.FieldID), run.C(entworkrun.FieldKind), run.C(entworkrun.FieldScope),
		run.C(entworkrun.FieldProjectSetID), run.C(entworkrun.FieldProjectID), run.C(entworkrun.FieldPageID),
		run.C(entworkrun.FieldInitiatedBy), run.C(entworkrun.FieldRetryCount))
	query.AppendSelectExprAs(postgres.Column(run.C(entworkrun.FieldCreatedAt)), "queued_at")
	query.AppendSelectExprAs(postgres.Call(postgres.Coalesce, postgres.Column(analysis.C(entanalysisrun.FieldMode)),
		postgres.Column(export.C(entexportrun.FieldMode)), ""), "mode")
	query.AppendSelectAs(work.C(entprojectset.FieldTeamID), "team_id")
	query.AppendSelectAs(work.C(entprojectset.FieldName), "project_set_name")
	query.AppendSelectExprAs(postgres.Call(postgres.Coalesce, postgres.Column(project.C(entproject.FieldName)), ""), "project_name")
	query.AppendSelectAs(account.C(entuser.FieldName), "initiator_name")
	query.AppendSelectExprAs(postgres.Column(run.C(entworkrun.FieldCancelled)), "stopped")
	query.Where(entsql.EQ(work.C(entprojectset.FieldTeamID), teamID))
	if filter.ProjectSetID != 0 {
		query.Where(entsql.EQ(run.C(entworkrun.FieldProjectSetID), filter.ProjectSetID))
	}
	if filter.Kind != "" {
		query.Where(entsql.EQ(run.C(entworkrun.FieldKind), filter.Kind))
	}
	if id != 0 {
		query.Where(entsql.EQ(run.C(entworkrun.FieldID), id))
	}
	itemScope := func(predicate *entsql.Predicate) *entsql.Selector {
		item := postgres.Table(enttaskitem.Table, "fi")
		where := []*entsql.Predicate{postgres.Compare(postgres.Column(item.C(enttaskitem.FieldRunID)), entsql.OpEQ, postgres.Column(run.C(entworkrun.FieldID)))}
		if predicate != nil {
			where = append(where, predicate)
		}
		return entsql.Dialect(dialect.Postgres).Select(item.C(enttaskitem.FieldID)).From(item).
			Where(entsql.And(where...))
	}
	if filter.ProjectID != 0 {
		query.Where(entsql.Or(entsql.EQ(run.C(entworkrun.FieldProjectID), filter.ProjectID),
			entsql.Exists(itemScope(entsql.EQ(postgres.Table(enttaskitem.Table, "fi").C(enttaskitem.FieldProjectID), filter.ProjectID)))))
	}
	if filter.PageID != 0 {
		query.Where(entsql.Or(entsql.EQ(run.C(entworkrun.FieldPageID), filter.PageID),
			entsql.Exists(itemScope(entsql.EQ(postgres.Table(enttaskitem.Table, "fi").C(enttaskitem.FieldPageID), filter.PageID)))))
	}
	if len(visible) == 0 {
		// A project-set run has no project column. It still requires access to
		// every frozen member; an empty readable set cannot expose that branch.
		return query.Where(entsql.False())
	}
	allowed := entsql.False()
	if len(visible) > 0 {
		permissions := make([]*entsql.Predicate, len(visible))
		for i, projectID := range visible {
			permissions[i] = entsql.EQ(run.C(entworkrun.FieldProjectID), projectID)
		}
		allowed = entsql.Or(permissions...)
	}
	// A project-scoped run is visible through its project. A project-set run has
	// no project column, so every frozen item must point at a readable project.
	hidden := entsql.False()
	if len(visible) > 0 {
		item := postgres.Table(enttaskitem.Table, "hi")
		allowedItems := make([]*entsql.Predicate, len(visible))
		for i, projectID := range visible {
			allowedItems[i] = entsql.EQ(item.C(enttaskitem.FieldProjectID), projectID)
		}
		hidden = entsql.Exists(entsql.Dialect(dialect.Postgres).Select(item.C(enttaskitem.FieldID)).From(item).
			Where(entsql.And(postgres.Compare(postgres.Column(item.C(enttaskitem.FieldRunID)), entsql.OpEQ, postgres.Column(run.C(entworkrun.FieldID))),
				entsql.Not(entsql.Or(allowedItems...)))))
	}
	query.Where(entsql.Or(allowed, entsql.And(entsql.IsNull(run.C(entworkrun.FieldProjectID)),
		entsql.Exists(itemScope(nil)))))
	query.Where(entsql.Not(hidden))
	return query
}

func workExpandedSelector() *entsql.Selector {
	run := postgres.Table("scoped", "r")
	task := postgres.Table(enttask.Table, "t")
	item := postgres.Table(enttaskitem.Table, "i")
	query := entsql.Dialect(dialect.Postgres).Select().From(run)
	query.Join(item).On(item.C(enttaskitem.FieldRunID), run.C("id"))
	query.LeftJoin(task).On(item.C(enttaskitem.FieldTaskID), task.C(enttask.FieldID))
	query.AppendSelect(run.C("id"), run.C("kind"), run.C("stopped"), run.C("initiated_by"))
	query.AppendSelectExprAs(postgres.Call(postgres.Coalesce, postgres.Column(task.C(enttask.FieldQueuedAt)),
		postgres.Column(run.C("queued_at"))), "queued_at")
	query.AppendSelectExprAs(postgres.Column(item.C(enttaskitem.FieldTaskID)), "task_id")
	query.AppendSelectExprAs(postgres.Call(postgres.Coalesce, postgres.Column(task.C(enttask.FieldStatus)),
		tasks.StatusCancelled), "status")
	query.AppendSelectAs(run.C("retry_count"), "retry_count")
	query.AppendSelectExprAs(postgres.Call(postgres.Coalesce, postgres.Column(task.C(enttask.FieldStorageBytes)), int64(0)), "storage_bytes")
	query.AppendSelect(task.C(enttask.FieldStartedAt), task.C(enttask.FieldFinishedAt))
	query.AppendSelect(item.C(enttaskitem.FieldProjectID), item.C(enttaskitem.FieldPageID), item.C(enttaskitem.FieldOrdinal))
	query.AppendSelectExprAs(postgres.Column(item.C(enttaskitem.FieldDisplayName)), "name")
	query.AppendSelectExprAs(postgres.Case(entsql.IsNull(task.C(enttask.FieldID)), "page_deleted",
		postgres.Call(postgres.Coalesce, postgres.Column(item.C(enttaskitem.FieldSkipReason)), "")), "skip_reason")
	return query
}

func workTargetsSelector() *entsql.Selector {
	expanded := postgres.Table("expanded", "x")
	project := postgres.Table(entproject.Table, "p")
	page := postgres.Table(entpage.Table, "f")
	query := entsql.Dialect(dialect.Postgres).Select().From(expanded)
	query.LeftJoin(project).On(project.C(entproject.FieldID), expanded.C("project_id"))
	query.LeftJoin(page).OnP(entsql.And(
		entsql.ColumnsEQ(page.C(entpage.FieldID), expanded.C("page_id")),
		entsql.ColumnsEQ(page.C(entpage.FieldProjectID), project.C(entproject.FieldID)),
	))
	target := entsql.And(entsql.NotNull(project.C(entproject.FieldID)),
		entsql.Or(entsql.IsNull(expanded.C("page_id")), entsql.NotNull(page.C(entpage.FieldID))),
		entsql.Or(entsql.NEQ(expanded.C("kind"), tasks.KindAnalysis), entsql.EQ(page.C(entpage.FieldKind), "image")))
	query.AppendSelectExprAs(postgres.Call(postgres.Coalesce, target, false), "target_exists")
	return query
}

func workItemsSelector(actorID int64) *entsql.Selector {
	expanded := postgres.Table("expanded", "x")
	export := postgres.Table(entexportrun.Table, "xr")
	project := postgres.Table(entproject.Table, "p")
	page := postgres.Table(entpage.Table, "f")
	artifact := postgres.Table(entasset.Table, "a")
	query := workTargetsSelector()
	query.LeftJoin(export).On(export.C(entexportrun.FieldID), expanded.C("id"))
	query.LeftJoin(artifact).OnP(entsql.And(
		entsql.ColumnsEQ(artifact.C(entasset.FieldID), export.C(entexportrun.FieldArtifactAssetID)),
		entsql.ColumnsEQ(artifact.C(entasset.FieldProjectID), expanded.C("project_id")),
	))
	query.AppendSelectAs(expanded.C("id"), "group_id")
	query.AppendSelect(expanded.C("kind"), expanded.C("stopped"), expanded.C("queued_at"), expanded.C("initiated_by"))
	query.AppendSelectAs(expanded.C("task_id"), "task_id")
	query.AppendSelectAs(expanded.C("status"), "status")
	query.AppendSelectAs(expanded.C("retry_count"), "retry_count")
	query.AppendSelectAs(expanded.C("storage_bytes"), "storage_bytes")
	query.AppendSelectAs(expanded.C("started_at"), "started_at")
	query.AppendSelectAs(expanded.C("finished_at"), "finished_at")
	query.AppendSelectAs(expanded.C("project_id"), "project_id")
	query.AppendSelectAs(expanded.C("page_id"), "page_id")
	query.AppendSelectAs(expanded.C("ordinal"), "ordinal")
	query.AppendSelectExprAs(postgres.Call(postgres.Coalesce, postgres.Column(expanded.C("name")), ""), "name")
	query.AppendSelectExprAs(postgres.Call(postgres.Coalesce, postgres.Column(expanded.C("skip_reason")), ""), "skip_reason")
	query.AppendSelectAs(export.C(entexportrun.FieldArtifactAssetID), "artifact_asset_id")
	available := postgres.Case(
		entsql.EQ(expanded.C("kind"), tasks.KindExport),
		entsql.And(entsql.EQ(expanded.C("status"), tasks.StatusSucceeded),
			entsql.EQ(artifact.C(entasset.FieldStatus), "ready"), entsql.EQ(artifact.C(entasset.FieldAccessState), "open")),
		postgres.Case(entsql.EQ(expanded.C("kind"), tasks.KindTerms),
			entsql.And(entsql.EQ(expanded.C("status"), tasks.StatusSucceeded),
				entsql.Or(entsql.IsNull(expanded.C("skip_reason")), entsql.EQ(expanded.C("skip_reason"), "")),
				entsql.EQ(expanded.C("initiated_by"), actorID)),
			entsql.And(entsql.EQ(expanded.C("status"), tasks.StatusSucceeded),
				entsql.EQ(expanded.C("initiated_by"), actorID), entsql.NotNull(project.C(entproject.FieldID)),
				entsql.NotNull(page.C(entpage.FieldID)))))
	query.AppendSelectExprAs(postgres.Call(postgres.Coalesce, available, false), "available")
	return query
}

func workSummariesSelector() *entsql.Selector {
	items := postgres.Table("items", "i")
	status := items.C("status")
	query := entsql.Dialect(dialect.Postgres).Select().From(items)
	query.AppendSelect(items.C("group_id"))
	query.AppendSelectExprAs(postgres.Call(postgres.Count), "total")
	query.AppendSelectExprAs(postgres.Filter(postgres.Call(postgres.Count), entsql.EQ(status, tasks.StatusQueued)), tasks.StatusQueued)
	query.AppendSelectExprAs(postgres.Filter(postgres.Call(postgres.Count), entsql.EQ(status, tasks.StatusRunning)), tasks.StatusRunning)
	query.AppendSelectExprAs(postgres.Filter(postgres.Call(postgres.Count), entsql.EQ(status, tasks.StatusSucceeded)), tasks.StatusSucceeded)
	query.AppendSelectExprAs(postgres.Filter(postgres.Call(postgres.Count), entsql.EQ(status, tasks.StatusFailed)), tasks.StatusFailed)
	query.AppendSelectExprAs(postgres.Filter(postgres.Call(postgres.Count), entsql.EQ(status, tasks.StatusCancelled)), tasks.StatusCancelled)
	query.AppendSelectExprAs(postgres.Call(postgres.Minimum, postgres.Column(items.C("started_at"))), "started_at")
	pending := postgres.Filter(postgres.Call(postgres.Count), entsql.Or(entsql.EQ(status, tasks.StatusQueued), entsql.EQ(status, tasks.StatusRunning)))
	query.AppendSelectExprAs(postgres.Case(postgres.Compare(pending, entsql.OpEQ, int64(0)),
		postgres.Call(postgres.Maximum, postgres.Column(items.C("finished_at"))), nil), "finished_at")
	query.AppendSelectExprAs(postgres.Call(postgres.Maximum, postgres.Column(items.C("retry_count"))), "retry_count")
	query.AppendSelectExprAs(postgres.Call(postgres.Coalesce,
		postgres.Filter(postgres.Call(postgres.Sum, postgres.Column(items.C("storage_bytes"))), entsql.IsTrue(items.C("available"))),
		int64(0)), "storage_bytes")
	query.AppendSelectExprAs(postgres.Call(postgres.Coalesce,
		postgres.Call(postgres.BoolOr, entsql.And(entsql.EQ(status, tasks.StatusFailed), entsql.IsTrue(items.C("target_exists")))),
		false), "retryable_failure")
	query.AppendSelectExprAs(postgres.Call(postgres.ArrayAgg, postgres.Column(items.C("project_id"))), "project_ids")
	query.GroupBy(items.C("group_id"))
	return query
}

func workRecordsSelector() *entsql.Selector {
	run := postgres.Table("scoped", "r")
	summaries := postgres.Table("summaries", "s")
	query := entsql.Dialect(dialect.Postgres).Select().From(run)
	query.Join(summaries).On(run.C("id"), summaries.C("group_id"))
	query.AppendSelect(run.C("id"), run.C("kind"), run.C("mode"), run.C("team_id"), run.C("project_set_id"),
		run.C("project_set_name"), run.C("project_id"), run.C("project_name"), run.C("page_id"),
		run.C("initiated_by"), run.C("initiator_name"), run.C("queued_at"), run.C("stopped"), run.C("scope"))
	query.AppendSelect(summaries.C("total"), summaries.C(tasks.StatusQueued), summaries.C(tasks.StatusRunning),
		summaries.C(tasks.StatusSucceeded), summaries.C(tasks.StatusFailed), summaries.C(tasks.StatusCancelled),
		summaries.C("retry_count"), summaries.C("storage_bytes"), summaries.C("started_at"),
		summaries.C("finished_at"), summaries.C("retryable_failure"), summaries.C("project_ids"))
	return query
}

func workReadWith(teamID int64, filter tasks.Filter, id int64, visible []int64, actorID int64) *entsql.WithBuilder {
	return entsql.With("scoped").As(workScopedSelector(teamID, filter, id, visible)).
		With("expanded").As(workExpandedSelector()).
		With("items").As(workItemsSelector(actorID)).
		With("summaries").As(workSummariesSelector()).
		With("records").As(workRecordsSelector())
}

type workGroupRow struct {
	ID               *int64  `db:"id"`
	Kind             *string `db:"kind"`
	Mode             *string `db:"mode"`
	TeamID           *int64  `db:"team_id"`
	ProjectSetID     *int64  `db:"project_set_id"`
	ProjectSetName   *string `db:"project_set_name"`
	ProjectID        *int64  `db:"project_id"`
	ProjectName      *string `db:"project_name"`
	PageID           *int64  `db:"page_id"`
	InitiatedBy      *int64  `db:"initiated_by"`
	InitiatorName    *string `db:"initiator_name"`
	QueuedAt         *int64  `db:"queued_at"`
	Stopped          *bool   `db:"stopped"`
	Total            *int    `db:"total"`
	Queued           *int    `db:"queued"`
	Running          *int    `db:"running"`
	Succeeded        *int    `db:"succeeded"`
	Failed           *int    `db:"failed"`
	Cancelled        *int    `db:"cancelled"`
	RetryCount       *int    `db:"retry_count"`
	StorageBytes     *int64  `db:"storage_bytes"`
	StartedAt        *int64  `db:"started_at"`
	FinishedAt       *int64  `db:"finished_at"`
	RetryableFailure *bool   `db:"retryable_failure"`
	Scope            *string `db:"scope"`
	ProjectIDs       []int64 `db:"project_ids"`
	ScopeTotal       int     `db:"scope_total"`
	ActiveCount      int     `db:"active_count"`
}

var workGroupColumns = [...]string{
	"id", "kind", "mode", "team_id", "project_set_id", "project_set_name", "project_id", "project_name",
	"page_id", "initiated_by", "initiator_name", "queued_at", "stopped", "total", tasks.StatusQueued,
	tasks.StatusRunning, tasks.StatusSucceeded, tasks.StatusFailed, tasks.StatusCancelled, "retry_count",
	"storage_bytes", "started_at", "finished_at", "retryable_failure", "scope", "project_ids",
}

type workItemRow struct {
	GroupID         int64  `db:"group_id"`
	Kind            string `db:"kind"`
	Stopped         bool   `db:"stopped"`
	QueuedAt        int64  `db:"queued_at"`
	InitiatedBy     int64  `db:"initiated_by"`
	TaskID          int64  `db:"task_id"`
	Status          string `db:"status"`
	RetryCount      int    `db:"retry_count"`
	StorageBytes    int64  `db:"storage_bytes"`
	StartedAt       *int64 `db:"started_at"`
	FinishedAt      *int64 `db:"finished_at"`
	ProjectID       int64  `db:"project_id"`
	PageID          *int64 `db:"page_id"`
	Ordinal         int    `db:"ordinal"`
	Name            string `db:"name"`
	SkipReason      string `db:"skip_reason"`
	ArtifactAssetID *int64 `db:"artifact_asset_id"`
	Available       bool   `db:"available"`
	TargetExists    bool   `db:"target_exists"`
}

var workItemColumns = [...]string{"group_id", "kind", "stopped", "queued_at", "initiated_by", "task_id",
	"status", "retry_count", "storage_bytes", "started_at", "finished_at", "project_id", "page_id",
	"ordinal", "name", "skip_reason", "artifact_asset_id", "available", "target_exists"}

func workGroupsQuery(teamID int64, filter tasks.Filter, id int64, visible []int64, actorID int64) *entsql.Selector {
	limit := taskLimit(filter.Limit)
	with := workReadWith(teamID, filter, id, visible, actorID)
	records := postgres.Table("records", "r")
	filtered := entsql.Dialect(dialect.Postgres).Select().From(records)
	if filter.Status != "" {
		filtered.Where(workRunStatusPredicate(filter.Status, records))
	}
	with.With("filtered").As(filtered)
	pageSource := postgres.Table("filtered", "f")
	groupPage := entsql.Dialect(dialect.Postgres).Select().From(pageSource)
	if filter.After > 0 {
		groupPage.Where(entsql.LT(pageSource.C("id"), filter.After))
	}
	groupPage.OrderBy(entsql.Desc(pageSource.C("id"))).Limit(limit + 1)
	groupPage.As("p")
	totalQuery := entsql.Dialect(dialect.Postgres).SelectExpr(postgres.Call(postgres.Count)).From(postgres.Table("filtered", "f"))
	activeSource := postgres.Table("items", "i")
	activeIDs := entsql.Dialect(dialect.Postgres).Select(activeSource.C("group_id")).Distinct().From(activeSource).
		Where(entsql.Or(entsql.EQ(activeSource.C("status"), tasks.StatusQueued), entsql.EQ(activeSource.C("status"), tasks.StatusRunning)))
	if filter.ProjectID != 0 {
		activeIDs.Where(entsql.EQ(activeSource.C("project_id"), filter.ProjectID))
	}
	if filter.PageID != 0 {
		activeIDs.Where(entsql.EQ(activeSource.C("page_id"), filter.PageID))
	}
	activeQuery := entsql.Dialect(dialect.Postgres).SelectExpr(postgres.Call(postgres.Count)).From(activeIDs.As("a"))
	counts := entsql.Dialect(dialect.Postgres).Select().As("m")
	counts.AppendSelectExprAs(postgres.Scalar(totalQuery), "total")
	counts.AppendSelectExprAs(postgres.Scalar(activeQuery), "active")
	rows := entsql.Dialect(dialect.Postgres).Select().From(counts).LeftJoin(groupPage)
	rows.OnP(entsql.ColumnsEQ(counts.C("total"), counts.C("total")))
	rows.AppendSelectAs(counts.C("total"), "scope_total")
	rows.AppendSelectAs(counts.C("active"), "active_count")
	for _, column := range workGroupColumns {
		rows.AppendSelect(groupPage.C(column))
	}
	rows.OrderBy(entsql.Desc(groupPage.C("id")))
	rows.Prefix(with)
	return rows
}

func (r *TaskRepository) readWorkGroups(ctx context.Context, access tasks.Access, filter tasks.Filter, id int64) ([]groupRead, int, int, error) {
	visible, err := taskVisibleProjects(access, filter)
	if err != nil {
		return nil, 0, 0, err
	}
	rows, err := postgres.EntMany[workGroupRow](ctx, r.db, workGroupsQuery(access.TeamID, filter, id, visible, access.Actor.ID))
	if err != nil {
		return nil, 0, 0, postgres.StorageError(err)
	}
	groups := make([]groupRead, 0, len(rows))
	total, active := 0, 0
	for i, row := range rows {
		if i == 0 {
			total, active = row.ScopeTotal, row.ActiveCount
		}
		if row.ID == nil {
			continue
		}
		value := groupRead{Group: tasks.Group{
			ID: rowInt64(row.ID), Kind: rowString(row.Kind), Scope: rowString(row.Scope), Mode: rowString(row.Mode),
			TeamID: rowInt64(row.TeamID), ProjectSetID: rowInt64(row.ProjectSetID), ProjectSetName: rowString(row.ProjectSetName),
			ProjectID: rowInt64(row.ProjectID), ProjectName: rowString(row.ProjectName), PageID: rowInt64(row.PageID),
			InitiatedBy: rowInt64(row.InitiatedBy), InitiatorName: rowString(row.InitiatorName),
			QueuedAt: postgres.Time(rowInt64(row.QueuedAt)), StartedAt: postgres.TimePointer(row.StartedAt),
			FinishedAt: postgres.TimePointer(row.FinishedAt), StorageBytes: rowInt64(row.StorageBytes),
			Counts: tasks.Counts{Total: rowInt(row.Total), Queued: rowInt(row.Queued), Running: rowInt(row.Running),
				Succeeded: rowInt(row.Succeeded), Failed: rowInt(row.Failed), Cancelled: rowInt(row.Cancelled)},
		}, Stopped: rowBool(row.Stopped), RetryableFailure: rowBool(row.RetryableFailure)}
		value.Group.RetryCount = row.RetryCount
		value.ProjectIDs = make([]jsonID, len(row.ProjectIDs))
		for j, projectID := range row.ProjectIDs {
			value.ProjectIDs[j] = jsonID(projectID)
		}
		value.Group.Status = tasks.State(value.Group.Counts)
		if value.Stopped && value.Group.Counts.Queued+value.Group.Counts.Running == 0 {
			value.Group.Status = tasks.StatusCancelled
		}
		actions, err := tasks.GroupActions(taskModel, access, value.Group, value.facts())
		if err != nil {
			return nil, 0, 0, err
		}
		value.Group.CanDelete, value.Group.CanCancel, value.Group.CanRetry = actions.CanDelete, actions.CanCancel, actions.CanRetry
		value.Group.DirectRetry = actions.RequiresDirectRetry
		groups = append(groups, value)
	}
	return groups, total, active, nil
}

func workItemsQuery(teamID int64, filter tasks.Filter, id int64, visible []int64, actorID int64) *entsql.Selector {
	limit := taskLimit(filter.Limit)
	with := entsql.With("scoped").As(workScopedSelector(teamID, filter, id, visible)).
		With("expanded").As(workExpandedSelector()).
		With("items").As(workItemsSelector(actorID))
	items := postgres.Table("items", "i")
	query := entsql.Dialect(dialect.Postgres).Select().From(items)
	for _, column := range workItemColumns {
		query.AppendSelect(items.C(column))
	}
	if filter.ProjectID != 0 {
		query.Where(entsql.EQ(items.C("project_id"), filter.ProjectID))
	}
	if filter.PageID != 0 {
		query.Where(entsql.EQ(items.C("page_id"), filter.PageID))
	}
	if filter.Status != "" {
		query.Where(entsql.EQ(items.C("status"), filter.Status))
	}
	query.OrderBy(items.C("ordinal"))
	query.Offset(int(filter.After))
	query.Limit(limit + 1)
	query.Prefix(with)
	return query
}

func (r *TaskRepository) readWorkItems(ctx context.Context, access tasks.Access, filter tasks.Filter, id int64) ([]workItemRow, string, error) {
	visible, err := taskVisibleProjects(access, filter)
	if err != nil {
		return nil, "", err
	}
	limit := taskLimit(filter.Limit)
	rows, err := postgres.EntMany[workItemRow](ctx, r.db, workItemsQuery(access.TeamID, filter, id, visible, access.Actor.ID))
	if err != nil {
		return nil, "", postgres.StorageError(err)
	}
	if len(rows) <= limit {
		return rows, "", nil
	}
	rows = rows[:limit]
	return rows, strconv.FormatInt(filter.After+int64(len(rows)), 10), nil
}

func (r *TaskRepository) listWork(ctx context.Context, access tasks.Access, filter tasks.Filter) (tasks.Page, error) {
	values, total, active, err := r.readWorkGroups(ctx, access, filter, 0)
	if err != nil {
		return tasks.Page{}, err
	}
	limit := taskLimit(filter.Limit)
	page := tasks.Page{Items: []tasks.Group{}, Total: total, ActiveCount: active}
	if len(values) > limit {
		values = values[:limit]
		page.NextCursor = strconv.FormatInt(values[len(values)-1].Group.ID, 10)
	}
	for _, value := range values {
		page.Items = append(page.Items, value.Group)
	}
	return page, nil
}

// RetryCandidates reads the complete admitted membership once. It shares live-target
// eligibility with detail reads, without loading result assets or display item fields.
func (r *TaskRepository) RetryCandidates(ctx context.Context, access tasks.Access, id int64) (tasks.RetrySelection, error) {
	values, _, _, err := r.readWorkGroups(ctx, access, tasks.Filter{Limit: 1}, id)
	if err != nil {
		return tasks.RetrySelection{}, err
	}
	if len(values) == 0 {
		return tasks.RetrySelection{}, &biz.Error{Code: biz.CodeNotFound, Message: "Task group not found"}
	}
	group := values[0].Group
	selection := tasks.RetrySelection{Group: group}
	if !group.CanRetry || group.DirectRetry {
		return selection, nil
	}
	visible, err := taskVisibleProjects(access, tasks.Filter{})
	if err != nil {
		return selection, err
	}
	with := entsql.With("scoped").As(workScopedSelector(access.TeamID, tasks.Filter{}, id, visible)).
		With("expanded").As(workExpandedSelector())
	expanded := postgres.Table("expanded", "x")
	query := workTargetsSelector().AppendSelect(expanded.C("task_id"), expanded.C("project_id"), expanded.C("status")).
		OrderBy(expanded.C("ordinal")).Prefix(with)
	rows, err := postgres.EntMany[struct {
		TaskID       int64  `db:"task_id"`
		ProjectID    int64  `db:"project_id"`
		Status       string `db:"status"`
		TargetExists bool   `db:"target_exists"`
	}](ctx, r.db, query)
	if err != nil {
		return selection, postgres.StorageError(err)
	}
	for _, row := range rows {
		model, err := taskModel(tasks.Metadata{ID: row.TaskID, Kind: group.Kind, ProjectID: row.ProjectID,
			InitiatedBy: group.InitiatedBy, Status: row.Status}, group.Scope)
		if err != nil {
			return selection, err
		}
		actions := model.Actions(tasks.ActionContext{Access: access, TargetExists: row.TargetExists,
			GroupActive: group.Counts.Queued+group.Counts.Running > 0, GroupStopped: values[0].Stopped, Scope: group.Scope})
		if actions.CanRetry {
			selection.TaskIDs = append(selection.TaskIDs, row.TaskID)
		} else {
			selection.Skipped++
		}
	}
	return selection, nil
}

func (r *TaskRepository) detailWork(ctx context.Context, access tasks.Access, id int64, filter tasks.Filter) (tasks.Detail, error) {
	parentFilter := filter
	parentFilter.After, parentFilter.Status, parentFilter.Limit = 0, "", 1
	values, _, _, err := r.readWorkGroups(ctx, access, parentFilter, id)
	if err != nil {
		return tasks.Detail{}, err
	}
	if len(values) == 0 {
		return tasks.Detail{}, &biz.Error{Code: biz.CodeNotFound, Message: "Task group not found"}
	}
	rows, next, err := r.readWorkItems(ctx, access, filter, id)
	if err != nil {
		return tasks.Detail{}, err
	}
	detail := tasks.Detail{Group: values[0].Group, Items: []tasks.Item{}, NextCursor: next}
	controls, err := tasks.MemberActions(taskModel, access, detail.Group, values[0].facts())
	if err != nil {
		return tasks.Detail{}, err
	}
	for _, row := range rows {
		item := tasks.Item{Target: tasks.Target{TaskID: row.TaskID, ProjectID: row.ProjectID, PageID: rowInt64(row.PageID), Name: row.Name},
			RetryCount: row.RetryCount, StorageBytes: row.StorageBytes, QueuedAt: postgres.Time(row.QueuedAt),
			StartedAt: postgres.TimePointer(row.StartedAt), FinishedAt: postgres.TimePointer(row.FinishedAt),
			Kind: row.Kind, Status: row.Status, Available: row.Available, ArtifactAssetID: row.ArtifactAssetID,
			SkippedReason: row.SkipReason}
		model, err := taskModel(tasks.Metadata{ID: item.TaskID, Kind: item.Kind, ProjectID: item.ProjectID,
			InitiatedBy: detail.Group.InitiatedBy, Status: item.Status}, detail.Group.Scope)
		if err != nil {
			return tasks.Detail{}, err
		}
		actions := model.Actions(tasks.ActionContext{Access: access, TargetExists: row.TargetExists,
			GroupActive:  detail.Group.Counts.Queued+detail.Group.Counts.Running > 0,
			GroupStopped: values[0].Stopped, Scope: detail.Group.Scope})
		item.CanCancel, item.CanRetry = controls.CanCancel && actions.CanCancel, controls.CanRetry && actions.CanRetry
		item.CanDelete = detail.Group.CanDelete
		detail.Items = append(detail.Items, item)
	}
	return detail, nil
}

func (r *TaskRepository) scopeWork(ctx context.Context, id int64) (tasks.GroupScope, error) {
	run := postgres.Table(entworkrun.Table, "r")
	work := postgres.Table(entprojectset.Table, "ps")
	query := entsql.Dialect(dialect.Postgres).Select().From(run).
		Join(work).On(run.C(entworkrun.FieldProjectSetID), work.C(entprojectset.FieldID)).
		Where(entsql.EQ(run.C(entworkrun.FieldID), id))
	query.AppendSelectAs(work.C(entprojectset.FieldTeamID), "team_id")
	query.AppendSelect(run.C(entworkrun.FieldProjectSetID), run.C(entworkrun.FieldInitiatedBy), run.C(entworkrun.FieldKind))
	query.AppendSelectExprAs(postgres.Call(postgres.Coalesce, postgres.Column(run.C(entworkrun.FieldProjectID)), int64(0)), "project_id")
	query.AppendSelectExprAs(postgres.Call(postgres.Coalesce, postgres.Column(run.C(entworkrun.FieldPageID)), int64(0)), "page_id")
	value, err := postgres.EntOne[struct {
		TeamID       int64  `db:"team_id"`
		ProjectSetID int64  `db:"project_set_id"`
		InitiatedBy  int64  `db:"initiated_by"`
		Kind         string `db:"kind"`
		ProjectID    int64  `db:"project_id"`
		PageID       int64  `db:"page_id"`
	}](ctx, r.db, query)
	if err != nil {
		return tasks.GroupScope{}, postgres.StorageError(err)
	}
	scope := tasks.GroupScope{TeamID: value.TeamID, ProjectSetID: value.ProjectSetID,
		ProjectID: value.ProjectID, PageID: value.PageID, InitiatedBy: value.InitiatedBy, Kind: value.Kind}
	rows, err := postgres.ORM(r.db).TaskItem.Query().
		Where(enttaskitem.RunIDEQ(id)).Select(enttaskitem.FieldProjectID).All(ctx)
	if err != nil {
		return scope, postgres.StorageError(err)
	}
	seen := map[int64]bool{}
	for _, row := range rows {
		if !seen[row.ProjectID] {
			seen[row.ProjectID] = true
			scope.ProjectIDs = append(scope.ProjectIDs, row.ProjectID)
		}
	}
	return scope, nil
}
