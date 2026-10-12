// Package metadata isolates offline identities and evidence from the application schema.
package metadata

import (
	"context"
	"fmt"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"poncis/migration/db/meta"
	"poncis/migration/internal/platform"
)

var detachedTables = []string{"migration_items", "legacy_artifacts", "term_base_merge_archive", "translation_merge_archive"}

type Report struct {
	TablesMoved     []string `json:"tables_moved"`
	AssetOrigins    int64    `json:"asset_origins"`
	HistoryOrigins  int64    `json:"history_origins"`
	ProtectedAssets int64    `json:"protected_assets"`
}

func Initialize(ctx context.Context, pool *pgxpool.Pool, runtimeRole string) error {
	return platform.InTx(ctx, pool, func(tx pgx.Tx) error {
		if err := lock(ctx, tx, runtimeRole); err != nil {
			return err
		}
		for _, table := range detachedTables {
			exists, err := tableExists(ctx, tx, "app", table)
			if err != nil {
				return err
			}
			if exists {
				return fmt.Errorf("app.%s still contains import evidence; run metadata detach first", table)
			}
		}
		return initialize(ctx, tx, runtimeRole)
	})
}

// Detach moves whole evidence tables and copies optional provenance before removing
// application-only columns. A failure rolls back all data and DDL together.
func Detach(ctx context.Context, pool *pgxpool.Pool, runtimeRole string) (Report, error) {
	report := Report{TablesMoved: []string{}}
	err := platform.InTx(ctx, pool, func(tx pgx.Tx) error {
		if err := lock(ctx, tx, runtimeRole); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `CREATE SCHEMA IF NOT EXISTS import_meta`); err != nil {
			return err
		}
		for _, table := range detachedTables {
			old, err := tableExists(ctx, tx, "app", table)
			if err != nil {
				return err
			}
			if !old {
				continue
			}
			present, err := tableExists(ctx, tx, "import_meta", table)
			if err != nil {
				return err
			}
			if present {
				return fmt.Errorf("both app.%s and import_meta.%s exist; refusing ambiguous evidence ownership", table, table)
			}
			if _, err := tx.Exec(ctx, "ALTER TABLE "+pgx.Identifier{"app", table}.Sanitize()+" SET SCHEMA import_meta"); err != nil {
				return err
			}
			report.TablesMoved = append(report.TablesMoved, table)
		}
		if err := initialize(ctx, tx, runtimeRole); err != nil {
			return err
		}
		for _, table := range detachedTables {
			if err := removeApplicationReferences(ctx, tx, table); err != nil {
				return err
			}
		}
		md5, err := columnExists(ctx, tx, "assets", "legacy_md5")
		if err != nil {
			return err
		}
		if md5 {
			result, err := tx.Exec(ctx, `INSERT INTO import_meta.asset_origins(asset_id,legacy_md5) SELECT id,legacy_md5 FROM app.assets WHERE legacy_md5 IS NOT NULL ON CONFLICT(asset_id) DO NOTHING`)
			if err != nil {
				return err
			}
			report.AssetOrigins = result.RowsAffected()
			var mismatch bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM app.assets a LEFT JOIN import_meta.asset_origins m ON m.asset_id=a.id WHERE a.legacy_md5 IS NOT NULL AND m.legacy_md5 IS DISTINCT FROM a.legacy_md5)`).Scan(&mismatch); err != nil {
				return err
			}
			if mismatch {
				return fmt.Errorf("asset provenance differs from its archived evidence")
			}
			if _, err := tx.Exec(ctx, `ALTER TABLE app.assets DROP COLUMN legacy_md5`); err != nil {
				return err
			}
		}
		ref, err := columnExists(ctx, tx, "translation_history", "migration_ref")
		if err != nil {
			return err
		}
		if ref {
			result, err := tx.Exec(ctx, `INSERT INTO import_meta.translation_history_origins(history_id,migration_ref) SELECT id,migration_ref FROM app.translation_history WHERE migration_ref IS NOT NULL ON CONFLICT(history_id) DO NOTHING`)
			if err != nil {
				return err
			}
			report.HistoryOrigins = result.RowsAffected()
			var mismatch bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM app.translation_history h LEFT JOIN import_meta.translation_history_origins m ON m.history_id=h.id WHERE h.migration_ref IS NOT NULL AND m.migration_ref IS DISTINCT FROM h.migration_ref)`).Scan(&mismatch); err != nil {
				return err
			}
			if mismatch {
				return fmt.Errorf("history provenance differs from its archived evidence")
			}
			if _, err := tx.Exec(ctx, `ALTER TABLE app.translation_history DROP COLUMN migration_ref`); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `ALTER TABLE app.assets DROP CONSTRAINT IF EXISTS assets_retention_check`); err != nil {
			return err
		}
		result, err := tx.Exec(ctx, `UPDATE app.assets SET retention='protected' WHERE retention='legacy_protected'`)
		if err != nil {
			return err
		}
		report.ProtectedAssets = result.RowsAffected()
		_, err = tx.Exec(ctx, `ALTER TABLE app.assets ADD CONSTRAINT assets_retention_check CHECK(retention IN ('normal','protected'))`)
		return err
	})
	if err != nil {
		return Report{}, err
	}
	return report, nil
}

func lock(ctx context.Context, tx pgx.Tx, runtimeRole string) error {
	if runtimeRole == "" {
		return fmt.Errorf("runtime role is required for evidence isolation")
	}
	var owner string
	if err := tx.QueryRow(ctx, `SELECT current_user`).Scan(&owner); err != nil {
		return err
	}
	if owner == runtimeRole {
		return fmt.Errorf("metadata must be owned by an offline role distinct from runtime")
	}
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, int64(726831913))
	return err
}
func initialize(ctx context.Context, tx pgx.Tx, runtimeRole string) error {
	raw, err := meta.Files.ReadFile("001_metadata.sql")
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, string(raw), pgx.QueryExecModeSimpleProtocol); err != nil {
		return err
	}
	role := pgx.Identifier{runtimeRole}.Sanitize()
	if _, err := tx.Exec(ctx, `REVOKE ALL ON SCHEMA import_meta FROM PUBLIC, `+role); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `REVOKE ALL ON ALL TABLES IN SCHEMA import_meta FROM PUBLIC, `+role)
	return err
}
func tableExists(ctx context.Context, tx pgx.Tx, schema, table string) (bool, error) {
	var exists bool
	err := tx.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, schema+"."+table).Scan(&exists)
	return exists, err
}
func columnExists(ctx context.Context, tx pgx.Tx, table, column string) (bool, error) {
	var exists bool
	err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM information_schema.columns WHERE table_schema='app' AND table_name=$1 AND column_name=$2)`, table, column).Scan(&exists)
	return exists, err
}
func removeApplicationReferences(ctx context.Context, tx pgx.Tx, table string) error {
	rows, err := tx.Query(ctx, `SELECT c.conname FROM pg_constraint c JOIN pg_class t ON t.oid=c.conrelid JOIN pg_namespace n ON n.oid=t.relnamespace WHERE n.nspname='import_meta' AND t.relname=$1 AND c.contype='f'`, table)
	if err != nil {
		return err
	}
	constraints := []string{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			rows.Close()
			return err
		}
		constraints = append(constraints, name)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, name := range constraints {
		if _, err := tx.Exec(ctx, "ALTER TABLE "+pgx.Identifier{"import_meta", table}.Sanitize()+" DROP CONSTRAINT "+pgx.Identifier{name}.Sanitize()); err != nil {
			return err
		}
	}
	return nil
}
