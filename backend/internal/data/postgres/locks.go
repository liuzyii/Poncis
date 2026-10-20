package postgres

import (
	"context"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
)

// AdvisoryLock serializes application keys for the lifetime of the caller's transaction.
// PostgreSQL owns this lock protocol; entity CRUD remains in Ent.
func AdvisoryLock(ctx context.Context, tx Tx, key string) error {
	_, err := EntExec(ctx, tx, entsql.Dialect(dialect.Postgres).SelectExpr(
		Call(AdvisoryTransactionLock, Call(HashTextExtended, key, 0)),
	))
	return err
}
