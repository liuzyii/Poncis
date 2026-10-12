package metadata

import (
	"context"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"os"
	"sync/atomic"
	"testing"
	"time"
)

var fixtureSequence atomic.Int64

func fixtureID() int64 { return fixtureSequence.Add(1) }

func TestDetachPreservesEvidenceAndRemovesRuntimeCoupling(t *testing.T) {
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
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	var occupied bool
	if err := pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pg_namespace WHERE nspname='app')`).Scan(&occupied); err != nil || occupied {
		t.Fatal("refusing occupied application schema")
	}
	const runtime = "poncis_metadata_runtime"
	exec(`CREATE ROLE poncis_metadata_runtime NOLOGIN`)
	exec(`CREATE SCHEMA app`)
	exec(`CREATE TABLE app.assets(id bigint PRIMARY KEY,legacy_md5 text,retention text NOT NULL CHECK(retention IN ('normal','legacy_protected')))`)
	exec(`CREATE TABLE app.translation_history(id bigint PRIMARY KEY,content text NOT NULL,migration_ref jsonb)`)
	if err := Initialize(ctx, pool, runtime); err != nil {
		t.Fatal(err)
	}
	for _, table := range detachedTables {
		exec("ALTER TABLE " + pgx.Identifier{"import_meta", table}.Sanitize() + " SET SCHEMA app")
	}
	exec(`ALTER TABLE app.legacy_artifacts ADD CONSTRAINT artifact_asset FOREIGN KEY(asset_id) REFERENCES app.assets(id)`)
	exec(`GRANT USAGE ON SCHEMA app TO poncis_metadata_runtime`)
	exec(`GRANT ALL ON ALL TABLES IN SCHEMA app TO poncis_metadata_runtime`)
	asset, blank, ordinary, history, plain := fixtureID(), fixtureID(), fixtureID(), fixtureID(), fixtureID()
	project, target, source := fixtureID(), fixtureID(), fixtureID()
	exec(`INSERT INTO app.assets VALUES($1,'md5-preserved','legacy_protected'),($2,'','legacy_protected'),($3,NULL,'normal')`, asset, blank, ordinary)
	exec(`INSERT INTO app.translation_history VALUES($1,'逐字保留正文','{"field":"proofread_content"}'),($2,'普通历史',NULL)`, history, plain)
	exec(`INSERT INTO app.migration_items VALUES('snapshot','Translation','old','translation',$1,'input-hash','imported','mapping-v1')`, source)
	exec(`INSERT INTO app.legacy_artifacts(id,project_id,target_id,asset_id) VALUES($1,$2,$3,$4)`, fixtureID(), project, target, asset)
	exec(`INSERT INTO app.term_base_merge_archive VALUES($1,$2,$3,NULL,$4,'{"term":"original"}','merged','2020-01-01')`, fixtureID(), fixtureID(), fixtureID(), fixtureID())
	exec(`INSERT INTO app.translation_merge_archive VALUES($1,$2,$3,$4,$5,'{"body":"original"}','2020-01-02')`, fixtureID(), fixtureID(), project, source, target)
	snapshots := map[string]string{}
	for _, table := range detachedTables {
		var raw string
		if err := pool.QueryRow(ctx, "SELECT to_jsonb(t)::text FROM "+pgx.Identifier{"app", table}.Sanitize()+" t").Scan(&raw); err != nil {
			t.Fatal(err)
		}
		snapshots[table] = raw
	}
	if err := Initialize(ctx, pool, runtime); err == nil {
		t.Fatal("fresh initialization silently accepted evidence in app")
	}
	report, err := Detach(ctx, pool, runtime)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.TablesMoved) != 4 || report.AssetOrigins != 2 || report.HistoryOrigins != 1 || report.ProtectedAssets != 2 {
		t.Fatalf("incomplete detach: %+v", report)
	}
	for _, table := range detachedTables {
		var raw string
		if err := pool.QueryRow(ctx, "SELECT to_jsonb(t)::text FROM "+pgx.Identifier{"import_meta", table}.Sanitize()+" t").Scan(&raw); err != nil || raw != snapshots[table] {
			t.Fatalf("evidence changed for %s", table)
		}
	}
	var value string
	if err := pool.QueryRow(ctx, `SELECT content FROM app.translation_history WHERE id=$1`, history).Scan(&value); err != nil || value != "逐字保留正文" {
		t.Fatal("ordinary history body changed")
	}
	if err := pool.QueryRow(ctx, `SELECT legacy_md5 FROM import_meta.asset_origins WHERE asset_id=$1`, blank).Scan(&value); err != nil || value != "" {
		t.Fatal("empty provenance was confused with absent provenance")
	}
	var columns int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM information_schema.columns WHERE table_schema='app' AND column_name IN ('legacy_md5','migration_ref')`).Scan(&columns); err != nil || columns != 0 {
		t.Fatal("application still contains provenance columns")
	}
	var runtimeUsage, runtimeRead bool
	if err := pool.QueryRow(ctx, `SELECT has_schema_privilege($1,'import_meta','USAGE'),has_table_privilege($1,'import_meta.migration_items','SELECT')`, runtime).Scan(&runtimeUsage, &runtimeRead); err != nil || runtimeUsage || runtimeRead {
		t.Fatal("runtime can still access offline identities")
	}
	exec(`DELETE FROM app.assets WHERE id=$1`, asset)
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM import_meta.legacy_artifacts`).Scan(&columns); err != nil || columns != 1 {
		t.Fatal("online deletion erased or was blocked by historical artifact")
	}
	if _, err := Detach(ctx, pool, runtime); err != nil {
		t.Fatal("repeat detach was not idempotent", err)
	}
	exec(`ALTER TABLE app.translation_history ADD COLUMN migration_ref jsonb`)
	exec(`UPDATE app.translation_history SET migration_ref='{"conflicting":true}' WHERE id=$1`, history)
	if _, err := Detach(ctx, pool, runtime); err == nil {
		t.Fatal("conflicting evidence was overwritten")
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM information_schema.columns WHERE table_schema='app' AND table_name='translation_history' AND column_name='migration_ref'`).Scan(&columns); err != nil || columns != 1 {
		t.Fatal("failed detach removed a source column")
	}
	if err := pool.QueryRow(ctx, `SELECT migration_ref->>'field' FROM import_meta.translation_history_origins WHERE history_id=$1`, history).Scan(&value); err != nil || value != "proofread_content" {
		t.Fatal("failed detach damaged existing provenance")
	}
}
