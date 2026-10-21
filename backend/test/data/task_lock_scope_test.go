package data_test

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"

	"poncis/backend/internal/biz/automation"
	"poncis/backend/internal/biz/delivery"
	"poncis/backend/internal/biz/tasks"
	"poncis/backend/internal/data/postgres"
	automationdata "poncis/backend/internal/data/postgres/automation"
	deliverydata "poncis/backend/internal/data/postgres/delivery"
	tasksdata "poncis/backend/internal/data/postgres/tasks"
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
	queue, err := river.NewClient(riverpgxv5.New(pool), &river.Config{Schema: "app"})
	if err != nil {
		t.Fatal(err)
	}
	automationRepo, err := automationdata.NewAutomationRepository(pool, queue)
	if err != nil {
		t.Fatal(err)
	}
	deliveryRepo, err := deliverydata.NewDeliveryRepository(pool, queue)
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{tasks.KindAnalysis, tasks.KindPrefill, tasks.KindExport} {
		t.Run(kind, func(t *testing.T) {
			var runID, taskID int64
			if err := postgres.InTx(ctx, pool, func(tx postgres.Tx) error {
				run, receipts, err := tasksdata.Admit(ctx, tx, tasks.Admission{Kind: kind, Scope: "page", ProjectSetID: setID,
					ProjectID: projectID, PageID: pageID, ActorID: actorID,
					Drafts: []tasks.Draft{{ProjectID: projectID, PageID: pageID}}})
				if err != nil {
					return err
				}
				runID, taskID = run, receipts[0].ID
				if kind == tasks.KindExport {
					err = tasksdata.NewStore(tx).CreateExportDetail(ctx, runID, "draft", "zip", "synthetic/lock-scope.zip", 0)
				}
				return err
			}); err != nil {
				t.Fatal(err)
			}
			parentUnlocked := func() error {
				parentTx, err := pool.Begin(ctx)
				if err != nil {
					return err
				}
				defer parentTx.Rollback(context.Background())
				var parent int64
				return parentTx.QueryRow(ctx, `SELECT id FROM app.work_run WHERE id=$1 FOR UPDATE NOWAIT`, runID).Scan(&parent)
			}
			switch kind {
			case tasks.KindAnalysis:
				err = automationRepo.Within(ctx, func(w automation.Writer) error {
					if _, err := w.LockAnalysis(ctx, taskID); err != nil {
						return err
					}
					return parentUnlocked()
				})
			case tasks.KindPrefill:
				err = automationRepo.Within(ctx, func(w automation.Writer) error {
					if _, err := w.LockTask(ctx, taskID); err != nil {
						return err
					}
					return parentUnlocked()
				})
			case tasks.KindExport:
				err = deliveryRepo.WithinExport(ctx, actorID, func(w delivery.ExportWriter) error {
					if _, err := w.LockExport(ctx, taskID); err != nil {
						return err
					}
					return parentUnlocked()
				})
			}
			if err != nil {
				t.Fatal("task lock acquired its parent in reverse group-control order", err)
			}
		})
	}
}
