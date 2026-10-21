package postgres

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	entmodel "poncis/backend/internal/data/postgres/ent"
	"poncis/backend/internal/data/postgres/ent/projectuseredit"
)

// ORM borrows exactly the supplied pool or transaction. It never creates another pool, commits
// an outer business transaction, or runs automatic migrations.
func ORM(db DBTX) *entmodel.Client { return entmodel.NewClient(entmodel.Driver(&entDriver{db: db})) }

// Notify publishes one invalidation on the caller's PostgreSQL transaction. The notification is
// visible only after commit: pg_notify delivers on commit and vanishes on rollback.
func Notify(ctx context.Context, db DBTX, projectID int64, objectID int64, kind string) error {
	raw, err := json.Marshal(Event{ProjectID: projectID, ObjectID: objectID, Kind: kind})
	if err != nil {
		return err
	}
	_, err = EntExec(ctx, db, entsql.Dialect(dialect.Postgres).SelectExpr(
		Call(PGNotify, "poncis_events", string(raw)),
	))
	return err
}

// editKind reports whether a notification kind also counts as recent project activity. Other
// notifications (export, prefill, analysis, role, membership, asset) must never credit an editor.
func editKind(kind string) bool {
	switch kind {
	case "project", "page", "source", "translation", "proof", "comment":
		return true
	}
	return false
}

// NotifyEdit credits one real edit to the given actor and publishes its notification, both in the
// caller's transaction. Attribution is explicit: no session setting and no trigger is involved, so
// a pooled connection never carries attribution between transactions.
func NotifyEdit(ctx context.Context, db DBTX, actorID, projectID, objectID int64, kind string) error {
	if !ValidID(actorID) {
		return errors.New("valid editing actor required")
	}
	if editKind(kind) {
		// One upsert keeps the database-clock millisecond monotonic for this (actor, project):
		// an older concurrent transaction may never move the recent-edit receipt backwards.
		insert := entsql.Dialect(dialect.Postgres).
			Insert(projectuseredit.Table).
			Columns(projectuseredit.FieldUserID, projectuseredit.FieldProjectID, projectuseredit.FieldLastEditedAt).
			Values(actorID, projectID, Call(NowMillis)).
			OnConflict(
				entsql.ConflictColumns(projectuseredit.FieldUserID, projectuseredit.FieldProjectID),
				entsql.ResolveWith(func(update *entsql.UpdateSet) {
					update.Set(projectuseredit.FieldLastEditedAt, Call(Greatest,
						Column(`"project_user_edit"."last_edited_at"`),
						Column(`"excluded"."last_edited_at"`),
					))
				}),
			)
		if _, err := EntExec(ctx, db, insert); err != nil {
			return err
		}
	}
	return Notify(ctx, db, projectID, objectID, kind)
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

// builtQuery renders a structured statement and surfaces its construction error first. Builders
// that expose QueryErr are rendered exactly once through it; every other builder renders through
// Query and then reports the error collected on the builder. A closed invalid node aborts
// rendering with the package's private expression error; recover that error only, so no statement
// reaches the database while every other panic keeps propagating untouched.
func builtQuery(query entsql.Querier) (statement string, args []any, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			invalid, ok := recovered.(*queryExpressionError)
			if !ok {
				panic(recovered)
			}
			statement, args, err = "", nil, invalid
		}
	}()
	if rendered, ok := query.(interface {
		QueryErr() (string, []any, error)
	}); ok {
		return rendered.QueryErr()
	}
	statement, args = query.Query()
	if report, ok := query.(interface{ Err() error }); ok {
		if reportErr := report.Err(); reportErr != nil {
			return "", nil, reportErr
		}
	}
	return statement, args, nil
}
func EntOne[T any](ctx context.Context, db DBTX, query entsql.Querier) (T, error) {
	statement, args, err := builtQuery(query)
	if err != nil {
		var zero T
		return zero, err
	}
	return One[T](ctx, db, statement, args...)
}
func EntMany[T any](ctx context.Context, db DBTX, query entsql.Querier) ([]T, error) {
	statement, args, err := builtQuery(query)
	if err != nil {
		return nil, err
	}
	return Many[T](ctx, db, statement, args...)
}
func EntExec(ctx context.Context, db DBTX, query entsql.Querier) (pgconn.CommandTag, error) {
	statement, args, err := builtQuery(query)
	if err != nil {
		return pgconn.CommandTag{}, err
	}
	tag, err := db.Exec(ctx, statement, args...)
	if err != nil {
		// Include the parameterized statement, never arguments or credential values.
		return tag, fmt.Errorf("Ent statement %s: %w", statement, err)
	}
	return tag, nil
}
