package data

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"poncis/backend/internal/biz/tasks"
	"poncis/backend/internal/data/postgres"
)

// A task transaction must leave the immutable parent available to a group
// controller. NOWAIT makes a reversed parent/task lock dependency deterministic.
func verifyTaskExecutionLockScope(t *testing.T, ctx context.Context, pool *pgxpool.Pool) {
	t.Helper()
	config := pool.Config().Copy()
	config.MaxConns = 2
	scoped, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	defer scoped.Close()
	pool = scoped
	actorID, setID, projectID, pageID := insertWorkFixture(t, ctx, pool)
	for _, kind := range []string{tasks.KindAnalysis, tasks.KindPrefill, tasks.KindExport} {
		t.Run(kind, func(t *testing.T) {
			var runID, taskID int64
			if err := postgres.InTx(ctx, pool, func(tx postgres.Tx) error {
				store := newWorkStore(tx)
				run, err := store.createRun(ctx, tasks.WorkRun{Kind: kind, Scope: "page", ProjectSetID: setID,
					ProjectID: projectID, PageID: pageID, InitiatedBy: actorID})
				if err != nil {
					return err
				}
				runID = run.ID
				switch kind {
				case tasks.KindAnalysis:
					err = store.createAnalysisDetail(ctx, runID, "text")
				case tasks.KindExport:
					err = store.createExportDetail(ctx, runID, "draft", "zip", "synthetic/lock-scope.zip", 0)
				}
				if err != nil {
					return err
				}
				value, err := createWorkTaskFixture(ctx, tx, runID)
				if err != nil {
					return err
				}
				taskID = value.ID
				_, err = store.createItem(ctx, tasks.TaskItem{RunID: runID, TaskID: taskID, ProjectID: projectID, PageID: pageID})
				return err
			}); err != nil {
				t.Fatal(err)
			}
			taskTx, err := pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer taskTx.Rollback(context.Background())
			switch kind {
			case tasks.KindAnalysis:
				_, err = readAnalysisTask(ctx, taskTx, taskID, true)
			case tasks.KindPrefill:
				_, err = readPrefillTask(ctx, taskTx, taskID, true)
			case tasks.KindExport:
				_, err = readExportRecord(ctx, taskTx, taskID, true)
			}
			if err != nil {
				t.Fatal(err)
			}
			parentTx, err := pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer parentTx.Rollback(context.Background())
			var parent int64
			if err := parentTx.QueryRow(ctx, `SELECT id FROM app.work_run WHERE id=$1 FOR UPDATE NOWAIT`, runID).Scan(&parent); err != nil || parent != runID {
				t.Fatal("task lock acquired its parent in reverse group-control order", parent, err)
			}
		})
	}
}
