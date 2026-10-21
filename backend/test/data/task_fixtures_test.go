package data_test

import (
	"context"
	"os"
	"strconv"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"poncis/backend/internal/biz/tasks"
	"poncis/backend/internal/data/postgres"
	tasksdata "poncis/backend/internal/data/postgres/tasks"
	redisdata "poncis/backend/internal/data/redis"
)

func resultTestStore(t *testing.T) *redisdata.Store {
	t.Helper()
	address := os.Getenv("PONCIS_REDIS_TEST_ADDRESS")
	if address == "" {
		t.Skip("requires an isolated Redis on 127.0.0.1:56380")
	}
	if address != "127.0.0.1:56380" {
		t.Fatal("refusing non-isolated Redis address")
	}
	store := redisdata.New(address, "")
	t.Cleanup(func() { _ = store.Close() })
	if err := store.Ping(context.Background()); err != nil {
		t.Fatal(err)
	}
	return store
}

// Test setup uses the real execution admission and binding operations; no alternate lifecycle
// implementation lives in the production work-store facade.
func createWorkTaskFixture(ctx context.Context, db postgres.TxBeginner, runID int64) (int64, error) {
	var id int64
	err := postgres.InTx(ctx, db, func(tx postgres.Tx) error {
		meta, err := tasksdata.CreateMetadata(ctx, tx, tasks.Metadata{})
		if err != nil {
			return err
		}
		store := tasksdata.NewStore(tx)
		if err = store.AttachTask(ctx, meta.ID, runID); err != nil {
			return err
		}
		id = meta.ID
		return nil
	})
	return id, err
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
