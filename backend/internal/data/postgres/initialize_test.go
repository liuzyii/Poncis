package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	dbinit "poncis/backend/db"
)

// The initialization set must stay self-consistent: files are applied in filename order, so the
// shared sequence/functions come first and the deferred foreign keys come last.
func TestInitSetOrderAndShape(t *testing.T) {
	names, err := fs.Glob(dbinit.Files, "*.sql")
	if err != nil || len(names) == 0 {
		t.Fatal(names, err)
	}
	if names[0] != "000_schema_and_functions.sql" {
		t.Fatalf("shared initialization must come first: %s", names[0])
	}
	if last := names[len(names)-1]; last != "027_foreign_keys.sql" {
		t.Fatalf("foreign keys must be applied last: %s", last)
	}
	for _, name := range names {
		raw, err := dbinit.Files.ReadFile(name)
		if err != nil {
			t.Fatal(name, err)
		}
		body := string(raw)
		for _, sourceSpecific := range []string{"import_meta", "migration_items", "legacy_artifacts", "merge_archive", "migration_ref", "legacy_md5", "legacy_protected"} {
			if strings.Contains(body, sourceSpecific) {
				t.Fatalf("%s contains offline import state %s", name, sourceSpecific)
			}
		}
		if strings.Contains(body, "CREATE TABLE schema_migrations") {
			// An empty database is initialized from this set; there is no change chain to track.
			t.Fatalf("%s reintroduces the migration ledger", name)
		}
		if strings.Contains(body, "CREATE TABLE app.river_") {
			// River owns its queue tables and creates them from its own migrations.
			t.Fatalf("%s defines River's own tables", name)
		}
	}
}

// openNotifyTestPool initializes its own throwaway database. Notifications are a PostgreSQL
// transaction property, so these narrow tests need a real server while all other package tests
// keep working without one.
func openNotifyTestPool(t *testing.T) (*pgxpool.Pool, context.Context) {
	t.Helper()
	dsn := os.Getenv("PONCIS_POSTGRES_TEST_DSN")
	if dsn == "" {
		t.Skip("requires a disposable PONCIS_POSTGRES_TEST_DSN")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	t.Cleanup(cancel)
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal("invalid disposable database configuration")
	}
	if config.ConnConfig.Database != "poncis_ddd_postgres_test" {
		t.Fatal("refusing to use a non-disposable database")
	}
	config.ConnConfig.RuntimeParams["search_path"] = "app,public"
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	var tables int
	if err = pool.QueryRow(ctx, `SELECT count(*) FROM pg_tables WHERE schemaname='app'`).Scan(&tables); err != nil {
		t.Fatal(err)
	}
	if tables != 0 {
		t.Fatal("requires a fresh disposable app schema")
	}
	if _, err = pool.Exec(ctx, `CREATE SCHEMA IF NOT EXISTS app`); err != nil {
		t.Fatal(err)
	}
	if err = Initialize(ctx, pool, Options{Schema: "app"}); err != nil {
		t.Fatalf("initialize the disposable database: %v", err)
	}
	// Reset between narrow tests that share the database, and never touch anything else.
	t.Cleanup(func() {
		dropCtx, dropCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer dropCancel()
		if _, err := pool.Exec(dropCtx, `DROP SCHEMA IF EXISTS app CASCADE`); err != nil {
			t.Errorf("reset the disposable app schema: %v", err)
		}
	})
	return pool, ctx
}

func TestTaskSchemaCompatibilityRejectsPreviousAndIncompleteModels(t *testing.T) {
	pool, ctx := openNotifyTestPool(t)
	if err := Ready(ctx, pool, "app"); err != nil {
		t.Fatalf("current initialization is not ready: %v", err)
	}
	for _, tc := range []struct {
		name, mutation string
	}{
		{"missing operation", `ALTER TABLE app.work_run RENAME TO missing_work_run`},
		{"missing analysis detail", `ALTER TABLE app.analysis_run RENAME TO missing_analysis_run`},
		{"missing export detail", `ALTER TABLE app.export_run RENAME TO missing_export_run`},
		{"missing frozen target", `ALTER TABLE app.task_item RENAME TO missing_task_item`},
		{"missing task owner link", `ALTER TABLE app.task RENAME COLUMN run_id TO missing_run_id`},
		{"legacy group alongside current schema", `CREATE TABLE app.task_group(id bigint)`},
		{"legacy per-kind task alongside current schema", `CREATE TABLE app.prefill_task(id bigint)`},
		{"old metadata ownership", `ALTER TABLE app.task ADD COLUMN kind text`},
		{"wrong operation counter type", `ALTER TABLE app.work_run ALTER COLUMN retry_count TYPE bigint`},
		{"wrong target order type", `ALTER TABLE app.task_item ALTER COLUMN ordinal TYPE bigint`},
		{"missing export output", `ALTER TABLE app.export_run RENAME COLUMN output_path TO missing_output_path`},
		{"required temporary admission link", `ALTER TABLE app.task ALTER COLUMN run_id SET NOT NULL`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tx, err := pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback(ctx)
			if _, err := tx.Exec(ctx, tc.mutation); err != nil {
				t.Fatal(err)
			}
			if err := checkAppSchema(ctx, tx, "app"); err == nil {
				t.Fatal("incompatible task schema was accepted")
			}
		})
	}
	if err := Ready(ctx, pool, "app"); err != nil {
		t.Fatalf("schema probes changed the current database: %v", err)
	}
}

// listenNotifyTest keeps one dedicated connection open for LISTEN, as the Bus does.
func listenNotifyTest(t *testing.T, ctx context.Context, config *pgx.ConnConfig) *pgx.Conn {
	t.Helper()
	conn, err := pgx.ConnectConfig(ctx, config.Copy())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = conn.Close(closeCtx)
	})
	if _, err = conn.Exec(ctx, `LISTEN poncis_events`); err != nil {
		t.Fatal(err)
	}
	return conn
}

func expectNotifyEvent(t *testing.T, ctx context.Context, conn *pgx.Conn, kind string) Event {
	t.Helper()
	waitCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	notification, err := conn.WaitForNotification(waitCtx)
	if err != nil {
		t.Fatalf("notification %q was not delivered: %v", kind, err)
	}
	if notification.Channel != "poncis_events" {
		t.Fatalf("unexpected notification channel %q", notification.Channel)
	}
	var event Event
	if err = json.Unmarshal([]byte(notification.Payload), &event); err != nil {
		t.Fatalf("notification payload %q: %v", notification.Payload, err)
	}
	if event.Kind != kind {
		t.Fatalf("notification kind = %q, want %q", event.Kind, kind)
	}
	return event
}

// A canceled wait discards the listening connection: the caller only needs the negative answer.
func expectNoNotifyEvent(t *testing.T, ctx context.Context, conn *pgx.Conn) {
	t.Helper()
	waitCtx, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	notification, err := conn.WaitForNotification(waitCtx)
	if err == nil {
		t.Fatalf("notification %q escaped uncommitted work", notification.Payload)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("listening connection failed before the deadline: %v", err)
	}
}

// PostgreSQL publishes on commit and discards on rollback. Nothing is inserted or polled.
func TestNotifyPublishesOnlyAfterCommit(t *testing.T) {
	pool, ctx := openNotifyTestPool(t)
	config := pool.Config().ConnConfig
	const projectID, objectID = int64(41), int64(42)

	uncommitted := listenNotifyTest(t, ctx, config)
	committed := listenNotifyTest(t, ctx, config)

	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = Notify(ctx, tx, projectID, objectID, "page"); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatal(err)
	}
	// The invalidation stays invisible while the business transaction is still open.
	expectNoNotifyEvent(t, ctx, uncommitted)
	if err = tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	event := expectNotifyEvent(t, ctx, committed, "page")
	if event.ProjectID != projectID || event.ObjectID != objectID {
		t.Fatalf("committed event = %+v", event)
	}
	// Drain the pre-commit listener's queued copy as well; otherwise a stale page event is the
	// first message any later assertion can observe.
	if stale := expectNotifyEvent(t, ctx, uncommitted, "page"); stale.ObjectID != objectID {
		t.Fatalf("stale event = %+v", stale)
	}

	// Listen only after the committed event has been consumed, so the negative check is clean.
	rolledBack := listenNotifyTest(t, ctx, config)
	tx, err = pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = Notify(ctx, tx, projectID, objectID+1, "source"); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatal(err)
	}
	if err = tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	// A rollback drops the pending notification instead of dispatching it later.
	expectNoNotifyEvent(t, ctx, rolledBack)
}

// NotifyEdit must stamp project_user_edit with the same database clock as other business writes
// and publish in that transaction, so a rollback leaves neither the attribution nor an event.
func TestNotifyEditStampsAndPublishesInTransaction(t *testing.T) {
	pool, ctx := openNotifyTestPool(t)
	var userID, teamID, setID, baseID, projectID, rollbackProjectID int64
	err := InTx(ctx, pool, func(tx Tx) error {
		if err := tx.QueryRow(ctx, `INSERT INTO usr(name,email,password_hash) VALUES('clock','clock@example.invalid','synthetic') RETURNING id`).Scan(&userID); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO team(name) VALUES('clock team') RETURNING id`).Scan(&teamID); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO project_set(team_id,name,source_language,target_language) VALUES($1,'clock work','ja','zh-CN') RETURNING id`, teamID).Scan(&setID); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO term_base(project_set_id) VALUES($1) RETURNING id`, setID).Scan(&baseID); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO project(project_set_id,name) VALUES($1,'clock project') RETURNING id`, setID).Scan(&projectID); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `INSERT INTO project(project_set_id,name) VALUES($1,'clock rollback') RETURNING id`, setID).Scan(&rollbackProjectID)
	})
	if err != nil {
		t.Fatal(err)
	}

	listener := listenNotifyTest(t, ctx, pool.Config().ConnConfig)
	var before int64
	if err = pool.QueryRow(ctx, `SELECT app.now_ms()`).Scan(&before); err != nil {
		t.Fatal(err)
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = NotifyEdit(ctx, tx, userID, projectID, projectID, "project"); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatal(err)
	}
	if err = tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if event := expectNotifyEvent(t, ctx, listener, "project"); event.ProjectID != projectID || event.ObjectID != projectID {
		t.Fatalf("edit notification = %+v", event)
	}
	var stamped, after int64
	if err = pool.QueryRow(ctx, `SELECT last_edited_at FROM project_user_edit WHERE user_id=$1 AND project_id=$2`, userID, projectID).Scan(&stamped); err != nil {
		t.Fatal(err)
	}
	if err = pool.QueryRow(ctx, `SELECT app.now_ms()`).Scan(&after); err != nil {
		t.Fatal(err)
	}
	if stamped < before || stamped > after {
		t.Fatalf("last_edited_at %d outside the database clock window [%d,%d]", stamped, before, after)
	}

	rollbackListener := listenNotifyTest(t, ctx, pool.Config().ConnConfig)
	tx, err = pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = NotifyEdit(ctx, tx, userID, rollbackProjectID, rollbackProjectID, "page"); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatal(err)
	}
	if err = tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	expectNoNotifyEvent(t, ctx, rollbackListener)
	var edits int
	if err = pool.QueryRow(ctx, `SELECT count(*) FROM project_user_edit WHERE user_id=$1 AND project_id=$2`, userID, rollbackProjectID).Scan(&edits); err != nil {
		t.Fatal(err)
	}
	if edits != 0 {
		t.Fatalf("rollback left %d recent-edit rows", edits)
	}
}
