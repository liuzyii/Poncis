// Package postgres owns connection, transaction and SQL driver infrastructure for data adapters.
// Its handles stay inside data and bootstrap; business and HTTP packages use business ports.
package postgres

import (
	"context"
	"errors"
	"net"
	"net/url"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Options is what the storage layer needs to open a pool. The application's whole configuration
// lives in bootstrap; this is only its database part.
type Options struct {
	Host           string
	Port           uint16
	Name           string
	User           string
	Password       string
	Schema         string
	SSLMode        string
	MaxConnections int32
	// InitUser and InitPassword belong to the owning role that initializes an empty schema.
	InitUser     string
	InitPassword string
}

// Tx is the actual pgx transaction shared by data adapters, never a business-layer contract.
type Tx = pgx.Tx

// TxBeginner is a handle that can start a transaction: a pool, or one connection.
type TxBeginner interface {
	DBTX
	Begin(context.Context) (Tx, error)
}

// NoRows reports whether a single-row query matched nothing.
func NoRows(err error) bool { return errors.Is(err, pgx.ErrNoRows) }

type DBTX interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}

// NextID reserves an ID when a physical object key or frozen snapshot needs it before insertion.
// Ordinary Ent inserts let the column default allocate it.
func NextID(ctx context.Context, db DBTX) (int64, error) {
	var id int64
	err := db.QueryRow(ctx, `SELECT nextval('app.object_id_seq')`).Scan(&id)
	return id, err
}
func ValidID(id int64) bool { return id > 0 }
func One[T any](ctx context.Context, db DBTX, query string, args ...any) (T, error) {
	rows, err := db.Query(ctx, query, args...)
	if err != nil {
		var zero T
		return zero, err
	}
	return pgx.CollectExactlyOneRow(rows, pgx.RowToStructByNameLax[T])
}
func Many[T any](ctx context.Context, db DBTX, query string, args ...any) ([]T, error) {
	rows, err := db.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByNameLax[T])
}
func InTx(ctx context.Context, db TxBeginner, fn func(Tx) error) error {
	tx, err := db.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() {
		rollbackCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = tx.Rollback(rollbackCtx)
	}()
	if err = fn(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// BindEditActor sets transaction-local attribution after identity and permission checks.
// A pooled read never sets persistent connection state; rollback also rolls back activity.
func BindEditActor(ctx context.Context, db Tx, userID int64) error {
	if !ValidID(userID) {
		return errors.New("valid editing actor required")
	}
	_, err := db.Exec(ctx, `SELECT set_config('app.edit_actor_id',$1,true)`, strconv.FormatInt(userID, 10))
	return err
}

// OpenInit opens a pool as the initialization role, which owns the schema. Without a separate
// role the runtime role would create and therefore own the tables it is supposed to be
// restricted from rewriting; that is refused rather than hidden.
func OpenInit(ctx context.Context, c Options) (*pgxpool.Pool, error) {
	if c.InitUser == "" {
		return nil, errors.New("DB_INIT_USER is required so initialization runs as the owning role")
	}
	owner := c
	owner.User, owner.Password = c.InitUser, c.InitPassword
	return Open(ctx, owner)
}
func Open(ctx context.Context, c Options) (*pgxpool.Pool, error) {
	if c.Host == "" || c.Name == "" || c.User == "" || c.Port == 0 || c.MaxConnections < 1 {
		return nil, errors.New("database configuration incomplete")
	}
	address := url.URL{Scheme: "postgres", User: url.UserPassword(c.User, c.Password), Host: net.JoinHostPort(c.Host, strconv.Itoa(int(c.Port))), Path: "/" + c.Name}
	query := url.Values{}
	mode := c.SSLMode
	if mode == "" {
		mode = "prefer"
	}
	query.Set("sslmode", mode)
	address.RawQuery = query.Encode()
	cfg, err := pgxpool.ParseConfig(address.String())
	if err != nil {
		return nil, err
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = pgx.Identifier{c.Schema}.Sanitize() + ",public"
	cfg.ConnConfig.RuntimeParams["application_name"] = "poncis"
	cfg.ConnConfig.RuntimeParams["statement_timeout"] = "30000"
	cfg.ConnConfig.RuntimeParams["idle_in_transaction_session_timeout"] = "30000"
	cfg.MaxConns = c.MaxConnections
	cfg.MaxConnIdleTime = 5 * time.Minute
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	if err = pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return pool, nil
}
