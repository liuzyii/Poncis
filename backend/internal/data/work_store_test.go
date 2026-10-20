package data

import (
	"context"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"poncis/backend/internal/biz/tasks"
	enttaskitem "poncis/backend/internal/data/ent/taskitem"
	"poncis/backend/internal/data/postgres"
)

// TestWorkStoreLifecycle uses only a disposable database. It exercises the
// generic persistence contract without any workflow detail, asset or River job.
func TestWorkStoreLifecycle(t *testing.T) {
	dsn := os.Getenv("PONCIS_WORK_TEST_DSN")
	if dsn == "" {
		t.Skip("requires a disposable PONCIS_WORK_TEST_DSN")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil || config.ConnConfig.Database != "poncis_work_store_test" {
		t.Fatal("invalid disposable work store database")
	}
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `CREATE SCHEMA IF NOT EXISTS app`); err != nil {
		t.Fatal(err)
	}
	var tables int
	if err = pool.QueryRow(ctx, `SELECT count(*) FROM pg_tables WHERE schemaname='app'`).Scan(&tables); err != nil {
		t.Fatal(err)
	}
	if tables == 0 {
		if err = postgres.Initialize(ctx, pool, postgres.Options{Schema: "app"}); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		cleanup, stop := context.WithTimeout(context.Background(), 15*time.Second)
		defer stop()
		_, _ = pool.Exec(cleanup, `DROP SCHEMA IF EXISTS app CASCADE`)
		pool.Close()
	})

	actorID, setID, projectID, pageID := insertWorkFixture(t, ctx, pool)
	store := newWorkStore(pool)
	run, err := store.createRun(ctx, tasks.WorkRun{Kind: tasks.KindPrefill, Scope: "page",
		ProjectSetID: setID, ProjectID: projectID, PageID: pageID, InitiatedBy: actorID, RetryCount: 2})
	if err != nil {
		t.Fatal(err)
	}
	if run.ID <= 0 || run.ProjectSetID != setID || run.ProjectID != projectID || run.PageID != pageID {
		t.Fatalf("unexpected run: %+v", run)
	}
	task, err := createWorkTaskFixture(ctx, pool, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if task.ID <= 0 || task.RunID != run.ID || task.Status != tasks.StatusQueued {
		t.Fatalf("unexpected task: %+v", task)
	}
	item, err := store.createItem(ctx, tasks.TaskItem{RunID: run.ID, TaskID: task.ID, Ordinal: 0,
		ProjectID: projectID, PageID: pageID, DisplayName: "page.png"})
	if err != nil {
		t.Fatal(err)
	}
	if item.ID <= 0 || item.TaskID != task.ID || item.DisplayName != "page.png" {
		t.Fatalf("unexpected item: %+v", item)
	}

	read, err := store.run(ctx, run.ID)
	if err != nil || read.ID != run.ID {
		t.Fatalf("read run: %+v %v", read, err)
	}
	readTask, err := store.task(ctx, task.ID)
	if err != nil || readTask.RunID != run.ID {
		t.Fatalf("read task: %+v %v", readTask, err)
	}
	storedItem, err := postgres.ORM(pool).TaskItem.Query().Where(enttaskitem.TaskIDEQ(task.ID)).Only(ctx)
	if err != nil || storedItem.PageID == nil || *storedItem.PageID != pageID || storedItem.RunID != run.ID {
		t.Fatalf("read item: %+v %v", storedItem, err)
	}

	claimed, ok, err := claimTaskMetadata(ctx, store.db, task.ID)
	if err != nil || !ok || claimed.Status != tasks.StatusRunning || claimed.StartedAt == nil {
		t.Fatalf("claim task: %+v %v %v", claimed, ok, err)
	}
	if _, ok, err = claimTaskMetadata(ctx, store.db, task.ID); err != nil || ok {
		t.Fatalf("second claim must be rejected: %v %v", ok, err)
	}
	claimedRun, err := store.run(ctx, run.ID)
	if err != nil || claimedRun.RetryCount != 2 {
		t.Fatal("execution claim changed the work run's retry count", claimedRun, err)
	}
	if changed, err := finishTaskMetadata(ctx, store.db, task.ID, tasks.StatusSucceeded, 8192); err != nil || !changed {
		t.Fatalf("finish task: %v %v", changed, err)
	}
	if changed, err := finishTaskMetadata(ctx, store.db, task.ID, tasks.StatusFailed, 0); err != nil || changed {
		t.Fatalf("terminal task must be immutable: %v %v", changed, err)
	}
	if readTask, err = store.task(ctx, task.ID); err != nil || readTask.FinishedAt == nil || readTask.Status != tasks.StatusSucceeded {
		t.Fatalf("terminal read: %+v %v", readTask, err)
	}
	if finished := requireTaskClock(t, ctx, pool, tasks.KindPrefill, task.ID); finished.StorageBytes != 8192 {
		t.Fatalf("terminal task lost its recorded storage: %+v", finished)
	}
}

// Test setup uses the real execution admission and binding operations; no alternate lifecycle
// implementation lives in the production work-store facade.
func createWorkTaskFixture(ctx context.Context, db postgres.TxBeginner, runID int64) (tasks.ExecutionTask, error) {
	var value tasks.ExecutionTask
	err := postgres.InTx(ctx, db, func(tx postgres.Tx) error {
		meta, err := createTaskMetadata(ctx, tx, tasks.Metadata{})
		if err != nil {
			return err
		}
		store := newWorkStore(tx)
		if err = store.attachTask(ctx, meta.ID, runID); err != nil {
			return err
		}
		value, err = store.task(ctx, meta.ID)
		return err
	})
	return value, err
}

func insertWorkFixture(t *testing.T, ctx context.Context, pool *pgxpool.Pool) (actorID, setID, projectID, pageID int64) {
	t.Helper()
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var teamID int64
	if err = tx.QueryRow(ctx, `INSERT INTO app.usr(name,email,password_hash) VALUES('work-test',$1,'x') RETURNING id`, "work-test-"+strconv.FormatInt(fixtureID(), 10)+"@example.test").Scan(&actorID); err != nil {
		t.Fatal(err)
	}
	if err = tx.QueryRow(ctx, `INSERT INTO app.team(name) VALUES('work-test') RETURNING id`).Scan(&teamID); err != nil {
		t.Fatal(err)
	}
	if err = tx.QueryRow(ctx, `INSERT INTO app.project_set(team_id,name,source_language,target_language) VALUES($1,'work-test','ja','zh-CN') RETURNING id`, teamID).Scan(&setID); err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(ctx, `INSERT INTO app.term_base(project_set_id) VALUES($1)`, setID); err != nil {
		t.Fatal(err)
	}
	if err = tx.QueryRow(ctx, `INSERT INTO app.project(project_set_id,name) VALUES($1,'work-test') RETURNING id`, setID).Scan(&projectID); err != nil {
		t.Fatal(err)
	}
	if err = tx.QueryRow(ctx, `INSERT INTO app.page(project_id,name,display_name,kind) VALUES($1,'work-test.png','work-test','image') RETURNING id`, projectID).Scan(&pageID); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	return actorID, setID, projectID, pageID
}
