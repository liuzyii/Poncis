package data_test

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"poncis/backend/internal/data/postgres"
)

// Only explicitly named disposable databases are initialized or cleaned here.
func openDatabase(t *testing.T, environment, database string, timeout time.Duration) (*pgxpool.Pool, context.Context) {
	t.Helper()
	dsn := os.Getenv(environment)
	if dsn == "" {
		t.Skip("requires a disposable " + environment)
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	t.Cleanup(cancel)
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil || config.ConnConfig.Database != database {
		t.Fatal("requires the explicitly named disposable database " + database)
	}
	config.ConnConfig.RuntimeParams["search_path"] = "app,public"
	config.MaxConns = 1
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	var tables int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM pg_tables WHERE schemaname='app'`).Scan(&tables); err != nil || tables != 0 {
		t.Fatal("requires an empty disposable app schema", err)
	}
	if _, err := pool.Exec(ctx, `CREATE SCHEMA IF NOT EXISTS app`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, stop := context.WithTimeout(context.Background(), 10*time.Second)
		defer stop()
		if _, err := pool.Exec(cleanup, `DROP SCHEMA app CASCADE`); err != nil {
			t.Error("clean disposable schema", err)
		}
	})
	if err := postgres.Initialize(ctx, pool, postgres.Options{Schema: "app"}); err != nil {
		t.Fatal("initialize disposable schema with one pooled connection", err)
	}
	return pool, ctx
}
