package postgres

import (
	"context"
	"errors"
	"fmt"
	"io/fs"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivermigrate"

	dbinit "poncis/backend/db"
)

// Initialize serializes application initialization in one transaction. River then uses its own
// migration lock after that connection has been returned to the same pool.
func Initialize(ctx context.Context, pool *pgxpool.Pool, opts Options) error {
	err := InTx(ctx, pool, func(tx Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, int64(726831912)); err != nil {
			return err
		}
		return initialize(ctx, tx, opts.Schema)
	})
	if err != nil {
		return err
	}
	migrator, err := rivermigrate.New(riverpgxv5.New(pool), &rivermigrate.Config{Schema: opts.Schema})
	if err != nil {
		return err
	}
	_, err = migrator.Migrate(ctx, rivermigrate.DirectionUp, nil)
	return err
}

// initialize applies the application initialization set only to an empty schema, as its owner.
func initialize(ctx context.Context, tx Tx, schema string) error {
	var existing int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM pg_tables WHERE schemaname = $1`, schema).Scan(&existing); err != nil {
		return err
	}
	if existing > 0 {
		return checkAppSchema(ctx, tx, schema)
	}
	entries, err := fs.Glob(dbinit.Files, "*.sql")
	if err != nil {
		return err
	}
	if len(entries) == 0 {
		return errors.New("initialization set is empty")
	}
	for _, name := range entries {
		raw, err := dbinit.Files.ReadFile(name)
		if err != nil {
			return err
		}
		// A file carries many statements, so it runs on the simple protocol, which also keeps
		// dollar-quoted function bodies intact.
		if _, err = tx.Exec(ctx, string(raw), pgx.QueryExecModeSimpleProtocol); err != nil {
			return fmt.Errorf("init %s: %w", name, err)
		}
	}
	return nil
}

// The initialization contract is a complete application schema, never an arbitrary nonempty one.
var applicationRelations = []string{
	"assets", "comments", "export_tasks", "file_versions", "files", "join_settings",
	"membership_requests", "memberships", "operation_requests", "outbox", "prefill_tasks",
	"project_sets", "project_tags", "project_user_edits", "projects", "role_permissions", "roles",
	"sessions", "source_history", "sources", "targets", "teams", "term_bases", "terms", "term_history",
	"analysis_tasks", "translation_history", "translations", "users", "membership_request_details",
	"project_details", "role_details", "target_details", "term_base_details",
}

func checkAppSchema(ctx context.Context, db DBTX, schema string) error {
	var missing []string
	if err := db.QueryRow(ctx, `SELECT COALESCE(array_agg(name),'{}'::text[]) FROM unnest($2::text[]) name
 WHERE to_regclass(format('%I.%I',$1::text,name)) IS NULL`, schema, applicationRelations).Scan(&missing); err != nil {
		return err
	}
	if len(missing) != 0 {
		return fmt.Errorf("incomplete application schema: %v", missing)
	}
	var compatible bool
	if err := db.QueryRow(ctx, `SELECT
 NOT EXISTS(SELECT 1 FROM information_schema.columns WHERE table_schema=$1 AND column_name='id' AND data_type<>'bigint')
 AND EXISTS(SELECT 1 FROM information_schema.columns WHERE table_schema=$1 AND table_name='sessions' AND column_name='token_hash' AND data_type='bytea')
 AND EXISTS(SELECT 1 FROM information_schema.columns WHERE table_schema=$1 AND table_name='membership_requests' AND column_name='creator_name_snapshot' AND data_type='text')
 AND EXISTS(SELECT 1 FROM information_schema.columns WHERE table_schema=$1 AND table_name='assets' AND column_name='name' AND data_type='text' AND is_nullable='NO')
 AND EXISTS(SELECT 1 FROM information_schema.columns WHERE table_schema=$1 AND table_name='assets' AND column_name='path' AND data_type='text' AND is_nullable='NO')
 AND EXISTS(SELECT 1 FROM information_schema.columns WHERE table_schema=$1 AND table_name='files' AND column_name='display_name' AND data_type='text' AND is_nullable='NO')
 AND EXISTS(SELECT 1 FROM information_schema.columns WHERE table_schema=$1 AND table_name='analysis_tasks' AND column_name='applied_items' AND data_type='jsonb' AND is_nullable='NO')
 AND to_regclass(format('%I.object_id_seq',$1::text)) IS NOT NULL`, schema).Scan(&compatible); err != nil {
		return err
	}
	if !compatible {
		return errors.New("application schema is incompatible; apply the matching schema update or initialize an empty database")
	}
	return nil
}

// Ready validates the application contract and River's own migration state.
func Ready(ctx context.Context, db DBTX, schema string) error {
	if err := checkAppSchema(ctx, db, schema); err != nil {
		return err
	}
	var version int
	if err := db.QueryRow(ctx, `SELECT COALESCE(max(version),0) FROM river_migration`).Scan(&version); err != nil {
		return err
	}
	if version < 1 {
		return errors.New("River schema not initialized")
	}
	return nil
}
