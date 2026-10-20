package postgres

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestStructuredQueryBindsDataAndRejectsSyntax(t *testing.T) {
	const payload = `'); DELETE FROM app.source; --`
	query := entsql.Dialect(dialect.Postgres).SelectExpr(Call(PGNotify, "poncis_events", payload))
	statement, args := query.Query()
	if strings.Contains(statement, payload) || !reflect.DeepEqual(args, []any{"poncis_events", payload}) {
		t.Fatalf("notification data was not bound: %q, %#v", statement, args)
	}
	for _, expression := range []entsql.Querier{
		Column(`id); DELETE FROM app.source; --`),
		Column(`count(*)`),
		JSONRows("targets", "x) JOIN app.usr ON true --"),
		Call(Function(255)),
		Arithmetic(1, entsql.OpEQ, 2),
		Call(Coalesce, Column(`count(*)`), "fallback"),
		Arithmetic(Column(`x; DELETE FROM app.task`), entsql.OpAdd, 1),
		BigInt(Column("x()")),
		Case(Compare(Column("x()"), entsql.OpEQ, 1), "yes", "no"),
	} {
		query := entsql.Dialect(dialect.Postgres).SelectExpr(expression)
		if _, _, err := builtQuery(query); err == nil {
			t.Fatal("query syntax accepted as an identifier, function, or arithmetic operator")
		}
	}
}

func TestStructuredQueryRejectsBeforeDatabaseExecution(t *testing.T) {
	ctx := context.Background()
	invalid := func() *entsql.Selector {
		return entsql.Dialect(dialect.Postgres).SelectExpr(Call(Coalesce, Column("x()"), 0))
	}
	db := rejectQueryDB{}
	if _, err := Eval[int64](ctx, db, Call(Coalesce, Column("x()"), 0)); err == nil {
		t.Fatal("Eval ignored invalid nested syntax")
	}
	if _, err := EntOne[struct{ ID int64 }](ctx, db, invalid()); err == nil {
		t.Fatal("EntOne ignored invalid nested syntax")
	}
	if _, err := EntMany[struct{ ID int64 }](ctx, db, invalid()); err == nil {
		t.Fatal("EntMany ignored invalid nested syntax")
	}
	if _, err := EntExec(ctx, db, invalid()); err == nil {
		t.Fatal("EntExec ignored invalid nested syntax")
	}
	for _, query := range []entsql.Querier{
		entsql.Dialect(dialect.Postgres).Insert("source").Columns("raw").Values(Call(Coalesce, Column("x()"), "")),
		entsql.Dialect(dialect.Postgres).Update("source").Set("raw", "text").Where(Compare(Column("x()"), entsql.OpEQ, 1)),
		entsql.Dialect(dialect.Postgres).Delete("source").Where(Compare(1, entsql.OpAdd, 2)),
	} {
		if _, err := EntExec(ctx, db, query); err == nil {
			t.Fatal("write builder ignored invalid nested syntax")
		}
	}
}

type rejectQueryDB struct{}

func (rejectQueryDB) Exec(context.Context, string, ...any) (pgconn.CommandTag, error) {
	panic("invalid query reached the database")
}
func (rejectQueryDB) Query(context.Context, string, ...any) (pgx.Rows, error) {
	panic("invalid query reached the database")
}
func (rejectQueryDB) QueryRow(context.Context, string, ...any) pgx.Row {
	panic("invalid query reached the database")
}

func TestStructuredQueryKeepsCTEParameterOrder(t *testing.T) {
	d := entsql.Dialect(dialect.Postgres)
	cte := d.With("scope").As(d.SelectExpr(Call(Coalesce, int64(10), int64(11))))
	query := d.SelectExpr(Case(Compare(Column("id"), entsql.OpEQ, int64(12)), "yes", "no")).
		From(entsql.Table(cte.Name())).Prefix(cte)
	statement, args := query.Query()
	if want := []any{int64(10), int64(11), int64(12), "yes", "no"}; !reflect.DeepEqual(args, want) {
		t.Fatalf("CTE bindings: got %#v, want %#v (%s)", args, want, statement)
	}
	if !strings.Contains(statement, "$5") || strings.Contains(statement, "?") {
		t.Fatalf("CTE PostgreSQL placeholders: %s", statement)
	}
}

func TestStructuredQueryDoesNotHideUnexpectedPanic(t *testing.T) {
	defer func() {
		if recovered := recover(); recovered != "unexpected implementation defect" {
			t.Fatalf("unexpected panic was hidden or changed: %v", recovered)
		}
	}()
	_, _, _ = builtQuery(entsql.ExprFunc(func(*entsql.Builder) {
		panic("unexpected implementation defect")
	}))
	t.Fatal("unexpected panic was swallowed")
}

func TestStructuredQueryKeepsNestedParameterOrder(t *testing.T) {
	subquery := entsql.Dialect(dialect.Postgres).SelectExpr(Call(Coalesce, Column(`"t"."started_at"`), int64(7)))
	query := entsql.Dialect(dialect.Postgres).SelectExpr(
		Case(Compare(Scalar(subquery), entsql.OpGTE, int64(8)), "saved", "empty"),
		Filter(Call(Count), entsql.EQ("status", "running")),
	)
	statement, args := query.Query()
	if want := []any{int64(7), int64(8), "saved", "empty", "running"}; !reflect.DeepEqual(args, want) {
		t.Fatalf("nested bindings: got %#v, want %#v (%s)", args, want, statement)
	}
	if !strings.Contains(statement, "$5") || strings.Contains(statement, "?") || strings.Contains(statement, "running") {
		t.Fatalf("nested PostgreSQL placeholders: %s", statement)
	}
}
