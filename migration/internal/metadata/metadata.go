// Package metadata initializes offline identities and evidence outside the application schema.
package metadata

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"poncis/migration/db/meta"
	"poncis/migration/internal/platform"
)

func Initialize(ctx context.Context, pool *pgxpool.Pool, runtimeRole string) error {
	return platform.InTx(ctx, pool, func(tx pgx.Tx) error {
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
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, int64(726831913)); err != nil {
			return err
		}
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
	})
}
