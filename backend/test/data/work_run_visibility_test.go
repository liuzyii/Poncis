package data_test

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/tasks"
	"poncis/backend/internal/data/postgres"
	tasksdata "poncis/backend/internal/data/postgres/tasks"
)

func verifyWorkRunVisibility(t *testing.T, ctx context.Context, pool *pgxpool.Pool) {
	t.Helper()
	actorID, setID, firstProject, _ := insertWorkFixture(t, ctx, pool)
	var teamID, secondProject int64
	if err := pool.QueryRow(ctx, `SELECT team_id FROM app.project_set WHERE id=$1`, setID).Scan(&teamID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO app.project(project_set_id,name) VALUES($1,'second chapter') RETURNING id`, setID).Scan(&secondProject); err != nil {
		t.Fatal(err)
	}
	var groupID int64
	if err := postgres.InTx(ctx, pool, func(tx postgres.Tx) error {
		store := tasksdata.NewStore(tx)
		run, err := store.CreateRun(ctx, tasks.WorkRun{Kind: tasks.KindTerms, Scope: "project_set", ProjectSetID: setID, InitiatedBy: actorID})
		if err != nil {
			return err
		}
		groupID = run.ID
		for ordinal, projectID := range []int64{firstProject, secondProject} {
			taskID, err := createWorkTaskFixture(ctx, tx, groupID)
			if err != nil {
				return err
			}
			if _, err := store.CreateItem(ctx, tasks.TaskItem{RunID: groupID, TaskID: taskID, ProjectID: projectID, Ordinal: ordinal}); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	repo, err := tasksdata.NewTaskRepository(pool, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, scenario := range []struct {
		name     string
		projects map[int64]tasks.Permissions
		visible  bool
	}{
		{"no readable projects", map[int64]tasks.Permissions{}, false},
		{"all projects explicitly unreadable", map[int64]tasks.Permissions{firstProject: {Read: false}, secondProject: {Read: false}}, false},
		{"only one frozen member readable", map[int64]tasks.Permissions{firstProject: {Read: true}}, false},
		{"all frozen members readable", map[int64]tasks.Permissions{firstProject: {Read: true}, secondProject: {Read: true}}, true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			access := tasks.Access{Actor: biz.Actor{ID: actorID}, TeamID: teamID, Projects: scenario.projects}
			page, err := repo.List(ctx, access, tasks.Filter{ProjectSetID: setID})
			if err != nil || (len(page.Items) == 1) != scenario.visible || (page.Total == 1) != scenario.visible || (page.ActiveCount == 1) != scenario.visible {
				t.Fatal("task listing leaked or hid a project-set run", page, err)
			}
			detail, err := repo.Detail(ctx, access, groupID, tasks.Filter{})
			if (err == nil) != scenario.visible || (err == nil && (detail.Group.ID != groupID || len(detail.Items) != 2)) {
				t.Fatal("task detail ignored complete frozen-scope visibility", detail, err)
			}
		})
	}
}

func verifyWorkTargetExistence(t *testing.T, ctx context.Context, pool *pgxpool.Pool) {
	t.Helper()
	actorID, setID, projectID, pageID := insertWorkFixture(t, ctx, pool)
	var teamID int64
	if err := pool.QueryRow(ctx, `SELECT team_id FROM app.project_set WHERE id=$1`, setID).Scan(&teamID); err != nil {
		t.Fatal(err)
	}
	repo, err := tasksdata.NewTaskRepository(pool, nil)
	if err != nil {
		t.Fatal(err)
	}
	access := tasks.Access{Actor: biz.Actor{ID: actorID, Admin: true}, TeamID: teamID,
		Projects: map[int64]tasks.Permissions{projectID: {Read: true, Source: true, Translation: true, Prefill: true, Export: true}}}
	type targetCase struct {
		kind, scope string
		pageID      int64
		runID       int64
	}
	cases := []targetCase{
		{kind: tasks.KindAnalysis, scope: "page", pageID: pageID},
		{kind: tasks.KindPrefill, scope: "page", pageID: pageID},
		{kind: tasks.KindExport, scope: "page", pageID: pageID},
		{kind: tasks.KindExport, scope: "project"},
		{kind: tasks.KindTerms, scope: "project"},
	}
	for i := range cases {
		scenario := &cases[i]
		if err := postgres.InTx(ctx, pool, func(tx postgres.Tx) error {
			store := tasksdata.NewStore(tx)
			run, err := store.CreateRun(ctx, tasks.WorkRun{Kind: scenario.kind, Scope: scenario.scope, ProjectSetID: setID,
				ProjectID: projectID, PageID: scenario.pageID, InitiatedBy: actorID})
			if err != nil {
				return err
			}
			scenario.runID = run.ID
			switch scenario.kind {
			case tasks.KindAnalysis:
				err = store.CreateAnalysisDetail(ctx, run.ID, "text")
			case tasks.KindExport:
				err = store.CreateExportDetail(ctx, run.ID, "draft", "zip", "synthetic/deleted-page.zip", 0)
			}
			if err != nil {
				return err
			}
			taskID, err := createWorkTaskFixture(ctx, tx, run.ID)
			if err != nil {
				return err
			}
			if _, err = store.CreateItem(ctx, tasks.TaskItem{RunID: run.ID, TaskID: taskID, ProjectID: projectID, PageID: scenario.pageID}); err != nil {
				return err
			}
			if _, _, err = tasksdata.ClaimMetadata(ctx, tx, taskID); err != nil {
				return err
			}
			_, err = tasksdata.FinishMetadata(ctx, tx, taskID, tasks.StatusFailed, 0)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		detail, err := repo.Detail(ctx, access, scenario.runID, tasks.Filter{})
		if err != nil || len(detail.Items) != 1 || !detail.Items[0].CanRetry {
			t.Fatal("live target should permit retry", scenario.kind, scenario.scope, detail, err)
		}
	}
	if _, err := pool.Exec(ctx, `DELETE FROM app.page WHERE id=$1`, pageID); err != nil {
		t.Fatal(err)
	}
	for _, scenario := range cases {
		t.Run(scenario.kind+"/"+scenario.scope, func(t *testing.T) {
			detail, err := repo.Detail(ctx, access, scenario.runID, tasks.Filter{})
			wantRetry := scenario.pageID == 0
			if err != nil || len(detail.Items) != 1 || detail.Items[0].CanRetry != wantRetry || detail.Group.CanRetry != wantRetry {
				t.Fatal("retry actions ignored the frozen target's existence", detail, err)
			}
		})
	}
}
