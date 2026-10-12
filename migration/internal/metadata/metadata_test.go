package metadata

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestInitializeIsolatesAndPreservesEvidence(t *testing.T) {
	dsn := os.Getenv("PONCIS_METADATA_TEST_DSN")
	if dsn == "" {
		t.Skip("requires isolated PONCIS_METADATA_TEST_DSN")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal("invalid isolated database configuration")
	}
	if cfg.ConnConfig.Database != "poncis_ddd_metadata_test" {
		t.Fatal("refusing non-disposable database")
	}
	cfg.MaxConns = 1
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	exec := func(sql string) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	const runtime = "poncis_metadata_runtime"
	exec(`CREATE ROLE poncis_metadata_runtime NOLOGIN`)
	exec(`CREATE SCHEMA app; CREATE TABLE app.assets(id bigint PRIMARY KEY)`)
	exec(`INSERT INTO app.assets VALUES(1)`)
	if err := Initialize(ctx, pool, runtime); err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO import_meta.asset_origins VALUES(1,'preserved-md5')`)
	// Initialization also revokes accidentally inherited runtime grants.
	exec(`GRANT USAGE ON SCHEMA import_meta TO poncis_metadata_runtime`)
	exec(`GRANT SELECT ON import_meta.asset_origins TO poncis_metadata_runtime`)
	if err := Initialize(ctx, pool, runtime); err != nil {
		t.Fatal(err)
	}
	var schemaUsage, tableRead bool
	if err := pool.QueryRow(ctx, `SELECT has_schema_privilege($1,'import_meta','USAGE'),has_table_privilege($1,'import_meta.asset_origins','SELECT')`, runtime).Scan(&schemaUsage, &tableRead); err != nil || schemaUsage || tableRead {
		t.Fatal("runtime can access offline evidence", err)
	}
	exec(`DELETE FROM app.assets WHERE id=1`)
	var value string
	if err := pool.QueryRow(ctx, `SELECT legacy_md5 FROM import_meta.asset_origins WHERE asset_id=1`).Scan(&value); err != nil || value != "preserved-md5" {
		t.Fatal("initialization or online deletion damaged offline evidence", err)
	}
	if err := Initialize(ctx, pool, "postgres"); err == nil {
		t.Fatal("runtime was accepted as the offline owner")
	}
}
