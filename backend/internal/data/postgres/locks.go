package postgres

import "context"

// AdvisoryLock serializes application keys for the lifetime of the caller's transaction.
// PostgreSQL owns this lock protocol; entity CRUD remains in Ent.
func AdvisoryLock(ctx context.Context, tx Tx, key string) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, key)
	return err
}
