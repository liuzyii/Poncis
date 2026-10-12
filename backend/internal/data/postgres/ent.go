package postgres

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"strings"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	entmodel "poncis/backend/internal/data/ent"
)

// ORM borrows exactly the supplied pool or transaction. It never creates another pool, commits
// an outer business transaction, or runs automatic migrations.
func ORM(db DBTX) *entmodel.Client { return entmodel.NewClient(entmodel.Driver(&entDriver{db: db})) }

// Notify records one outbox row for the project observer. The database owns its identity column.
func Notify(ctx context.Context, db DBTX, projectID int64, objectID int64, kind string) error {
	return ORM(db).Outbox.Create().
		SetProjectID(projectID).
		SetObjectID(objectID).
		SetKind(kind).
		Exec(ctx)
}

type entDriver struct{ db DBTX }

func (d *entDriver) Dialect() string { return dialect.Postgres }
func (d *entDriver) Close() error    { return nil }
func (d *entDriver) Tx(ctx context.Context) (dialect.Tx, error) {
	if _, bound := d.db.(pgx.Tx); bound {
		return dialect.NopTx(d), nil
	}
	beginner, ok := d.db.(interface {
		Begin(context.Context) (pgx.Tx, error)
	})
	if !ok {
		return nil, errors.New("Ent requires a transaction-capable database")
	}
	tx, err := beginner.Begin(ctx)
	if err != nil {
		return nil, err
	}
	return &entOwnedTx{entDriver: entDriver{db: tx}, tx: tx, ctx: ctx}, nil
}
func (d *entDriver) Exec(ctx context.Context, query string, args any, value any) error {
	parameters, ok := args.([]any)
	if !ok {
		return fmt.Errorf("Ent parameters: %T", args)
	}
	tag, err := d.db.Exec(ctx, query, parameters...)
	if err != nil {
		return err
	}
	if value == nil {
		return nil
	}
	result, ok := value.(*sql.Result)
	if !ok {
		return fmt.Errorf("Ent result: %T", value)
	}
	*result = entResult{tag: tag}
	return nil
}
func (d *entDriver) Query(ctx context.Context, query string, args any, value any) error {
	parameters, ok := args.([]any)
	if !ok {
		return fmt.Errorf("Ent parameters: %T", args)
	}
	result, ok := value.(*entsql.Rows)
	if !ok {
		return fmt.Errorf("Ent rows: %T", value)
	}
	rows, err := d.db.Query(ctx, query, parameters...)
	if err != nil {
		return err
	}
	// pgx can defer a server error until the first Next. Ent asks for columns before Next,
	// so prefetch that first row to surface constraint failures with their original SQLSTATE.
	hasFirst := rows.Next()
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	*result = entsql.Rows{ColumnScanner: &entRows{Rows: rows, first: true, hasFirst: hasFirst}}
	return nil
}

type entOwnedTx struct {
	entDriver
	tx  pgx.Tx
	ctx context.Context
}

func (t *entOwnedTx) Commit() error { return t.tx.Commit(t.ctx) }
func (t *entOwnedTx) Rollback() error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	return t.tx.Rollback(ctx)
}

type entResult struct{ tag pgconn.CommandTag }

func (r entResult) LastInsertId() (int64, error) { return 0, errors.New("PostgreSQL uses RETURNING") }
func (r entResult) RowsAffected() (int64, error) { return r.tag.RowsAffected(), nil }

type entRows struct {
	pgx.Rows
	first    bool
	hasFirst bool
}

func (r *entRows) Next() bool {
	if r.first {
		r.first = false
		return r.hasFirst
	}
	return r.Rows.Next()
}

// Ent's insert path scans generated identifiers into database/sql driver.Value. pgx needs an
// sql.Scanner to apply its database/sql codec, preserving the generated int64 value.
func (r *entRows) Scan(dest ...any) error {
	for i, value := range dest {
		if target, ok := value.(*driver.Value); ok {
			dest[i] = &entSQLValue{target: target}
		}
	}
	return r.Rows.Scan(dest...)
}

type entSQLValue struct{ target *driver.Value }

func (v *entSQLValue) Scan(value any) error {
	*v.target = value
	return nil
}

func (r *entRows) Close() error        { r.Rows.Close(); return r.Rows.Err() }
func (r *entRows) NextResultSet() bool { return false }
func (r *entRows) Columns() ([]string, error) {
	if err := r.Rows.Err(); err != nil {
		return nil, err
	}
	fields := r.FieldDescriptions()
	columns := make([]string, len(fields))
	for i, f := range fields {
		columns[i] = f.Name
	}
	return columns, nil
}
func (r *entRows) ColumnTypes() ([]*sql.ColumnType, error) {
	return nil, errors.New("Use typed Ent fields or EntOne/EntMany projections")
}

// EntSelect is the PostgreSQL dialect builder for composite-key tables and existing joined
// views. CRUD on ordinary entities uses generated ORM builders.
func EntSelect(table string, columns ...string) *entsql.Selector {
	if len(columns) == 0 {
		columns = []string{"*"}
	}
	// Existing named projections are comma-separated field lists, not one column.
	// Values and expressions belong to predicates/builders, never this identifier list.
	fields := make([]string, 0, len(columns))
	for _, column := range columns {
		for _, name := range strings.Split(column, ",") {
			fields = append(fields, strings.TrimSpace(name))
		}
	}
	return entsql.Dialect(dialect.Postgres).Select(fields...).From(entsql.Table(table))
}
func EntOne[T any](ctx context.Context, db DBTX, query entsql.Querier) (T, error) {
	statement, args := query.Query()
	return One[T](ctx, db, statement, args...)
}
func EntMany[T any](ctx context.Context, db DBTX, query entsql.Querier) ([]T, error) {
	statement, args := query.Query()
	return Many[T](ctx, db, statement, args...)
}
func EntExec(ctx context.Context, db DBTX, query entsql.Querier) (pgconn.CommandTag, error) {
	statement, args := query.Query()
	tag, err := db.Exec(ctx, statement, args...)
	if err != nil {
		// Include the parameterized statement, never arguments or credential values.
		return tag, fmt.Errorf("Ent statement %s: %w", statement, err)
	}
	return tag, nil
}
func EntScan(ctx context.Context, db DBTX, query entsql.Querier, dest ...any) error {
	statement, args := query.Query()
	return db.QueryRow(ctx, statement, args...).Scan(dest...)
}
