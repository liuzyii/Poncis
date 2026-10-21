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

// Admit verifies stored ownership and freezes a complete ordered task set in the caller's transaction.
func Admit(ctx context.Context, tx postgres.Tx, admission tasks.Admission) (int64, []tasks.Metadata, error) {
	if err := admission.Validate(); err != nil {
		return 0, nil, err
	}
	projectIDs := make([]any, 0, len(admission.Drafts))
	seen := make(map[int64]bool, len(admission.Drafts))
	for _, draft := range admission.Drafts {
		if !seen[draft.ProjectID] {
			projectIDs = append(projectIDs, draft.ProjectID)
			seen[draft.ProjectID] = true
		}
	}
	type projectScope struct {
		ID           int64  `db:"id"`
		ProjectSetID int64  `db:"project_set_id"`
		TeamID       int64  `db:"team_id"`
		Name         string `db:"name"`
	}
	project := postgres.Table(entprojectdetail.Table, "p")
	query := entsql.Dialect(dialect.Postgres).Select(project.C(entprojectdetail.FieldID),
		project.C(entprojectdetail.FieldProjectSetID), project.C(entprojectdetail.FieldTeamID), project.C(entprojectdetail.FieldName)).
		From(project).Where(entsql.In(project.C(entprojectdetail.FieldID), projectIDs...))
	projects, err := postgres.EntMany[projectScope](ctx, tx, query)
	if err != nil {
		return 0, nil, err
	}
	if len(projects) != len(projectIDs) {
		return 0, nil, postgres.ErrInvalid("Task project is missing")
	}
	if admission.ProjectSetID == 0 {
		admission.ProjectSetID = projects[0].ProjectSetID
	}
	names := make(map[int64]string, len(projects))
	for _, project := range projects {
		if project.ProjectSetID != admission.ProjectSetID || project.TeamID != projects[0].TeamID {
			return 0, nil, postgres.ErrInvalid("Task group cannot cross project sets")
		}
		names[project.ID] = project.Name
	}
	displayNames := make([]string, len(admission.Drafts))
	for i, draft := range admission.Drafts {
		displayNames[i] = names[draft.ProjectID]
		if draft.PageID == 0 {
			continue
		}
		page := postgres.Table(entpage.Table, "p")
		query := entsql.Dialect(dialect.Postgres).Select(page.C(entpage.FieldProjectID), page.C(entpage.FieldDisplayName), page.C(entpage.FieldName)).
			From(page).Where(entsql.EQ(page.C(entpage.FieldID), draft.PageID))
		row, err := postgres.EntOne[struct {
			ProjectID   int64  `db:"project_id"`
			DisplayName string `db:"display_name"`
			Name        string `db:"name"`
		}](ctx, tx, query)
		if err != nil {
			return 0, nil, fmt.Errorf("read page target: %w", err)
		}
		if row.ProjectID != draft.ProjectID {
			return 0, nil, postgres.ErrInvalid("Task page belongs to another project")
		}
		displayNames[i] = row.DisplayName
		if row.DisplayName == "" {
			displayNames[i] = row.Name
		}
	}
	if admission.Kind == tasks.KindTerms {
		if err := admitTermGroup(ctx, tx, admission.ProjectSetID); err != nil {
			return 0, nil, err
		}
	}
	return NewStore(tx).admit(ctx, admission, displayNames)
}
