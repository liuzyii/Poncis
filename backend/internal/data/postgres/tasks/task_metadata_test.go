package tasks

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"poncis/backend/internal/biz/tasks"
)

// Opt in against a local PostgreSQL connection. A session-local temporary table
// shadows task; this test never reads or changes any application's task rows.
func TestFailMetadataPostgresPreservesReplacementGeneration(t *testing.T) {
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
		CREATE TEMP TABLE task (id bigint PRIMARY KEY, project_id bigint NOT NULL,
		queued_at bigint NOT NULL, status text NOT NULL, finished_at bigint, storage_bytes bigint NOT NULL);
		INSERT INTO task VALUES (17, 3, 1000, 'running', NULL, 77)`)
	if err != nil {
		t.Fatal(err)
	}
	expected := tasks.Metadata{ID: 17, ProjectID: 3, QueuedAt: time.UnixMilli(1000)}
	if _, err = db.Exec(ctx, `UPDATE task SET queued_at=1001 WHERE id=17`); err != nil {
		t.Fatal(err)
	}
	if changed, err := FailMetadata(ctx, db, expected); err != nil || changed {
		t.Fatal("old generation changed its replacement", changed, err)
	}
	var status string
	var finished *int64
	var storage int64
	if err = db.QueryRow(ctx, `SELECT status, finished_at, storage_bytes FROM task WHERE id=17`).Scan(&status, &finished, &storage); err != nil || status != "running" || finished != nil || storage != 77 {
		t.Fatal("replacement receipt was modified", status, finished, storage, err)
	}
	expected.QueuedAt = time.UnixMilli(1001)
	if changed, err := FailMetadata(ctx, db, expected); err != nil || !changed {
		t.Fatal("current generation did not record its failure", changed, err)
	}
	if err = db.QueryRow(ctx, `SELECT status, finished_at, storage_bytes FROM task WHERE id=17`).Scan(&status, &finished, &storage); err != nil || status != "failed" || finished == nil || storage != 77 {
		t.Fatal("failure receipt lost its state, timestamp or storage", status, finished, storage, err)
	}
	firstFinished := *finished
	if changed, err := FailMetadata(ctx, db, expected); err != nil || changed {
		t.Fatal("terminal failure was recorded twice", changed, err)
	}
	if err = db.QueryRow(ctx, `SELECT finished_at FROM task WHERE id=17`).Scan(&finished); err != nil || *finished != firstFinished {
		t.Fatal("terminal timestamp changed", finished, err)
	}
}
