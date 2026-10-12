package platform

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ReserveIDs obtains a batch from the same sequence as runtime and trigger-created objects.
// Sequence gaps after a dry run or failure are normal; IDs must never be reclaimed.
func ReserveIDs(ctx context.Context, db *pgxpool.Pool, count int) ([]int64, error) {
	rows, err := db.Query(ctx, `SELECT nextval('app.object_id_seq') FROM generate_series(1, $1::integer)`, count)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}
func InTx(ctx context.Context, db *pgxpool.Pool, fn func(pgx.Tx) error) error {
	tx, err := db.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = tx.Rollback(cleanup)
	}()
	if err = fn(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
