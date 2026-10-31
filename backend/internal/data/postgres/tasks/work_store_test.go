package tasks

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"poncis/backend/internal/biz/tasks"
)

func TestAdmissionPostgresStoresRunAndTasksAtomically(t *testing.T) {
	dsn := os.Getenv("PONCIS_METADATA_TEST_DATABASE")
	if dsn == "" {
		t.Skip("set PONCIS_METADATA_TEST_DATABASE to run the PostgreSQL receipt regression")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	db, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal("cannot connect to the local PostgreSQL test database")
	}
	defer db.Close(context.Background())
	_, err = db.Exec(ctx, `SET search_path = pg_temp, app, public;
		CREATE TEMP TABLE work_run(id bigserial PRIMARY KEY, kind text, scope text, project_set_id bigint,
			project_id bigint, page_id bigint, initiated_by bigint, retry_count integer,
			created_at bigint DEFAULT 1000);
		CREATE TEMP TABLE task(id bigserial PRIMARY KEY, run_id bigint, ordinal integer, project_id bigint,
			page_id bigint, display_name text CHECK(display_name <> 'reject'), status text, skip_reason text,
			storage_bytes bigint DEFAULT 0, queued_at bigint, started_at bigint, finished_at bigint);`)
	if err != nil {
		t.Fatal(err)
	}
	admission := tasks.Admission{Kind: tasks.KindAnalysis, Scope: "page", ProjectSetID: 1, ProjectID: 2,
		PageID: 3, ActorID: 9, Drafts: []tasks.Draft{{ProjectID: 2, PageID: 3}}}
	for _, fail := range []bool{true, false} {
		tx, err := db.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		name := "page"
		if fail {
			name = "reject"
		}
		runID, receipts, err := NewStore(tx).admit(ctx, admission, []string{name})
		if fail {
			if err == nil {
				t.Fatal("test did not reject the task write")
			}
			if err := tx.Rollback(ctx); err != nil {
				t.Fatal(err)
			}
			var count int
			if err := db.QueryRow(ctx, `SELECT count(*) FROM work_run`).Scan(&count); err != nil || count != 0 {
				t.Fatal("failed admission left a run without a task", count, err)
			}
			continue
		}
		if err != nil || len(receipts) != 1 {
			t.Fatal(runID, receipts, err)
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		var stored int64
		if err := db.QueryRow(ctx, `SELECT r.id FROM work_run r JOIN task t ON t.run_id=r.id WHERE t.id=$1`, receipts[0].ID).Scan(&stored); err != nil || stored != runID {
			t.Fatal("committed receipt lost its run", stored, err)
		}
	}
}
