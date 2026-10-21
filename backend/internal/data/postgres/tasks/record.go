package tasks

import (
	"context"
	"fmt"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/tasks"
	"poncis/backend/internal/data/postgres"
	entpage "poncis/backend/internal/data/postgres/ent/page"
	entprojectdetail "poncis/backend/internal/data/postgres/ent/projectdetail"
	entprojectset "poncis/backend/internal/data/postgres/ent/projectset"
	enttask "poncis/backend/internal/data/postgres/ent/task"
)

// admitTermGroup serializes the active terminology admission check for one work. The work row is
// the mutex; the query itself reads current task receipts, never a cached active flag.
func admitTermGroup(ctx context.Context, tx postgres.Tx, projectSetID int64) error {
	if projectSetID <= 0 {
		return postgres.ErrInvalid("Term group requires a project set")
	}
	work := postgres.Table(entprojectset.Table, "ps")
	lock := entsql.Dialect(dialect.Postgres).Select(work.C(entprojectset.FieldID)).From(work).
		Where(entsql.EQ(work.C(entprojectset.FieldID), projectSetID)).
		ForUpdate()
	if _, err := postgres.EntExec(ctx, tx, lock); err != nil {
		return err
	}
	run := postgres.Table("work_run", "r")
	task := postgres.Table(enttask.Table, "t")
	busy := entsql.Dialect(dialect.Postgres).Select().From(run).
		Join(task).On(task.C(enttask.FieldRunID), run.C("id")).
		Where(entsql.And(entsql.EQ(run.C("project_set_id"), projectSetID),
			entsql.EQ(run.C("kind"), tasks.KindTerms),
			entsql.IsFalse(run.C("cancelled")),
			entsql.In(task.C(enttask.FieldStatus), tasks.StatusQueued, tasks.StatusRunning)))
	active, err := postgres.Eval[bool](ctx, tx, entsql.Exists(busy))
	if err != nil {
		return err
	}
	if active {
		return &biz.Error{Code: biz.CodeConflict, Message: "该作品已有术语提取任务在排队或执行，请等待完成或取消后再试。"}
	}
	return nil
}

// recordWorkRun freezes references, never execution state. Its caller owns the
// receipt/queue transaction. Each admission has new concrete task identifiers.
func Record(ctx context.Context, tx postgres.Tx, record tasks.Record) (int64, error) {
	if err := record.Validate(); err != nil {
		return 0, err
	}
	ids := make([]int64, len(record.Targets))
	for i, target := range record.Targets {
		ids[i] = target.TaskID
	}
	// One concrete task belongs to exactly one user action. Reject an execution already
	// frozen by another work run before binding the new targets.
	reused, err := postgres.Eval[bool](ctx, tx, entsql.Exists(frozenReceiptQuery(ids)))
	if err != nil {
		return 0, err
	}
	if reused {
		return 0, postgres.ErrInvalid("Task receipt already belongs to a group")
	}
	ordered := make([]tasks.Target, len(ids))
	switch record.Kind {
	case tasks.KindAnalysis, tasks.KindPrefill:
		for i, target := range record.Targets {
			taskTable := postgres.Table(enttask.Table, "t")
			query := entsql.Dialect(dialect.Postgres).Select(taskTable.C(enttask.FieldID)).From(taskTable).
				Where(entsql.EQ(taskTable.C(enttask.FieldID), target.TaskID))
			if _, err = postgres.EntOne[struct {
				ID int64 `db:"id"`
			}](ctx, tx, query); err != nil {
				return 0, fmt.Errorf("read page task: %w", err)
			}
			pageTable := postgres.Table(entpage.Table, "f")
			pageQuery := entsql.Dialect(dialect.Postgres).Select(pageTable.C(entpage.FieldProjectID),
				pageTable.C(entpage.FieldDisplayName), pageTable.C(entpage.FieldName)).From(pageTable).
				Where(entsql.EQ(pageTable.C(entpage.FieldID), target.PageID))
			pageRow, pageErr := postgres.EntOne[struct {
				ProjectID   int64  `db:"project_id"`
				DisplayName string `db:"display_name"`
				Name        string `db:"name"`
			}](ctx, tx, pageQuery)
			if pageErr != nil {
				return 0, fmt.Errorf("read page target: %w", pageErr)
			}
			if pageRow.ProjectID != target.ProjectID {
				return 0, postgres.ErrInvalid("Task page belongs to another project")
			}
			name := pageRow.DisplayName
			if name == "" {
				name = pageRow.Name
			}
			ordered[i] = tasks.Target{TaskID: target.TaskID, ProjectID: target.ProjectID, PageID: target.PageID, Name: name}
		}
	case tasks.KindTerms:
		// Term child IDs are reserved before inserting their required parent.
		copy(ordered, record.Targets)
	default:
		return 0, postgres.ErrInvalid("Unknown task kind")
	}
	projectIDs := make([]int64, 0, len(ordered))
	projectsSeen := make(map[int64]bool, len(ordered))
	for _, target := range ordered {
		if !projectsSeen[target.ProjectID] {
			projectIDs = append(projectIDs, target.ProjectID)
			projectsSeen[target.ProjectID] = true
		}
	}
	type projectScope struct {
		ID           int64
		ProjectSetID int64 `db:"project_set_id"`
		TeamID       int64 `db:"team_id"`
		Name         string
	}
	project := postgres.Table(entprojectdetail.Table, "p")
	query := entsql.Dialect(dialect.Postgres).Select(
		project.C(entprojectdetail.FieldID),
		project.C(entprojectdetail.FieldProjectSetID),
		project.C(entprojectdetail.FieldTeamID),
		project.C(entprojectdetail.FieldName),
	).From(project)
	projectArgs := make([]any, len(projectIDs))
	for i, id := range projectIDs {
		projectArgs[i] = id
	}
	query.Where(entsql.In(project.C(entprojectdetail.FieldID), projectArgs...))
	projects, err := postgres.EntMany[projectScope](ctx, tx, query)
	if err != nil {
		return 0, err
	}
	if len(projects) != len(projectIDs) {
		return 0, postgres.ErrInvalid("Task project is missing")
	}
	projectByID := make(map[int64]projectScope, len(projects))
	teamID := projects[0].TeamID
	if record.ProjectSetID == 0 {
		record.ProjectSetID = projects[0].ProjectSetID
	}
	for _, project := range projects {
		if project.ProjectSetID != record.ProjectSetID || project.TeamID != teamID {
			return 0, postgres.ErrInvalid("Task group cannot cross project sets")
		}
		projectByID[project.ID] = project
	}
	if record.Kind == tasks.KindTerms {
		for i := range ordered {
			ordered[i].Name = projectByID[ordered[i].ProjectID].Name
		}
		if err = admitTermGroup(ctx, tx, record.ProjectSetID); err != nil {
			return 0, err
		}
	}
	runStore := NewStore(tx)
	run, err := runStore.CreateRun(ctx, tasks.WorkRun{Kind: record.Kind, Scope: record.Scope,
		ProjectSetID: record.ProjectSetID, ProjectID: record.ProjectID, PageID: record.PageID,
		InitiatedBy: record.ActorID, RetryCount: record.RetryCount})
	if err != nil {
		return 0, fmt.Errorf("create work run: %w", err)
	}
	if record.Kind == tasks.KindAnalysis {
		if err = runStore.CreateAnalysisDetail(ctx, run.ID, record.Mode); err != nil {
			return 0, fmt.Errorf("create analysis detail: %w", err)
		}
	}
	if record.Kind != tasks.KindTerms {
		for ordinal, target := range ordered {
			if _, err = runStore.CreateItem(ctx, tasks.TaskItem{RunID: run.ID, TaskID: target.TaskID, Ordinal: ordinal,
				ProjectID: target.ProjectID, PageID: target.PageID, DisplayName: target.Name}); err != nil {
				return 0, fmt.Errorf("create task item: %w", err)
			}
			if err = runStore.AttachTask(ctx, target.TaskID, run.ID); err != nil {
				return 0, fmt.Errorf("attach task: %w", err)
			}
		}
	}
	return run.ID, nil
}

// frozenReceiptQuery expands every stored group's frozen targets, so one target
// identity can be rejected before it is admitted to a second group.
func frozenReceiptQuery(ids []int64) *entsql.Selector {
	item := postgres.Table("task_item", "i")
	receipts := make([]any, len(ids))
	for i, id := range ids {
		receipts[i] = id
	}
	return entsql.Dialect(dialect.Postgres).Select(item.C("id")).From(item).
		Where(entsql.In(item.C("task_id"), receipts...))
}
