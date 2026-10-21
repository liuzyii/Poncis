package data_test

import (
	"context"
	"os"
	"strconv"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/automation"
	"poncis/backend/internal/biz/delivery"
	"poncis/backend/internal/biz/tasks"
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

// Repository workflows use the real concrete policies; HTTP acceptance exercises production assembly.
func taskFactory(base tasks.Metadata) (tasks.Task, error) {
	switch base.Kind {
	case tasks.KindAnalysis:
		return automation.AnalysisTask{Base: base}, nil
	case tasks.KindPrefill:
		return automation.PrefillTask{Base: base}, nil
	case tasks.KindTerms:
		return automation.TermTask{Base: base}, nil
	case tasks.KindExport:
		return delivery.ExportTask{Base: base}, nil
	default:
		return nil, &biz.Error{Code: biz.CodeInvalid, Message: "Unknown task kind"}
	}
}
