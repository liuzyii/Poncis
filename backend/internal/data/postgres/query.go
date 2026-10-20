package postgres

import (
	"context"
	"strings"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
)

// Eval runs one scalar expression through the same Ent dialect builder as the
// entity queries, borrowing the caller's existing connection or transaction.
func Eval[T any](ctx context.Context, db DBTX, expression entsql.Querier) (T, error) {
	selector := entsql.Dialect(dialect.Postgres).SelectExpr(expression)
	query, args, err := builtQuery(selector)
	var value T
	if err != nil {
		return value, err
	}
	err = db.QueryRow(ctx, query, args...).Scan(&value)
	return value, err
}

// Function names are closed here. Application queries compose Ent nodes; they do
// not accept SQL fragments, operators, casts, or function names from callers.
type Function uint8

const (
	NowMillis Function = iota
	NextValue
	Coalesce
	Greatest
	Absolute
	Count
	ArrayAgg
	Sum
	Minimum
	Maximum
	BoolOr
	JSONElements
	RegexpReplace
	TextLength
	AdvisoryTransactionLock
	AdvisorySessionLock
	TryAdvisorySessionLock
	TryAdvisoryTransactionLock
	AdvisorySessionUnlock
	HashTextExtended
	PGNotify
)

// Call is an Ent expression with a fixed function and bound arguments. Column
// references and subqueries are explicit nodes rather than SQL-looking strings.
func Call(function Function, arguments ...any) entsql.Querier {
	if function > PGNotify {
		return invalidExpression()
	}
	return expression(func(b *entsql.Builder) {
		switch function {
		case NowMillis:
			b.Ident("app").WriteByte('.').Ident("now_ms")
		case NextValue:
			b.Ident("pg_catalog").WriteByte('.').Ident("nextval")
		case Coalesce:
			b.WriteString("COALESCE")
		case Greatest:
			b.WriteString("GREATEST")
		case Absolute:
			b.Ident("pg_catalog").WriteByte('.').Ident("abs")
		case Count:
			b.Ident("pg_catalog").WriteByte('.').Ident("count")
		case ArrayAgg:
			b.Ident("pg_catalog").WriteByte('.').Ident("array_agg")
		case Sum:
			b.Ident("pg_catalog").WriteByte('.').Ident("sum")
		case Minimum:
			b.Ident("pg_catalog").WriteByte('.').Ident("min")
		case Maximum:
			b.Ident("pg_catalog").WriteByte('.').Ident("max")
		case BoolOr:
			b.Ident("pg_catalog").WriteByte('.').Ident("bool_or")
		case JSONElements:
			b.Ident("pg_catalog").WriteByte('.').Ident("jsonb_array_elements")
		case RegexpReplace:
			b.Ident("pg_catalog").WriteByte('.').Ident("regexp_replace")
		case TextLength:
			b.Ident("pg_catalog").WriteByte('.').Ident("length")
		case AdvisoryTransactionLock:
			b.Ident("pg_catalog").WriteByte('.').Ident("pg_advisory_xact_lock")
		case AdvisorySessionLock:
			b.Ident("pg_catalog").WriteByte('.').Ident("pg_advisory_lock")
		case TryAdvisorySessionLock:
			b.Ident("pg_catalog").WriteByte('.').Ident("pg_try_advisory_lock")
		case TryAdvisoryTransactionLock:
			b.Ident("pg_catalog").WriteByte('.').Ident("pg_try_advisory_xact_lock")
		case AdvisorySessionUnlock:
			b.Ident("pg_catalog").WriteByte('.').Ident("pg_advisory_unlock")
		case HashTextExtended:
			b.Ident("pg_catalog").WriteByte('.').Ident("hashtextextended")
		case PGNotify:
			b.Ident("pg_catalog").WriteByte('.').Ident("pg_notify")
		default:
			b.AddError(&queryExpressionError{})
			return
		}
		b.WriteByte('(')
		func() {
			if function == Count && len(arguments) == 0 {
				b.WriteByte('*')
			} else {
				b.Args(arguments...)
			}
		}()
		b.WriteByte(')')
	})
}

// Column is only for schema-owned identifiers (including Ent-qualified columns).
func Column(name string) entsql.Querier {
	if !queryIdentifier(name) {
		return invalidExpression()
	}
	return expression(func(b *entsql.Builder) { b.Ident(name) })
}

func Scalar(query *entsql.Selector) entsql.Querier {
	return expression(func(b *entsql.Builder) {
		b.WriteByte('(').Join(query).WriteByte(')')
	})
}

func Compare(left any, operator entsql.Op, right any) *entsql.Predicate {
	if operator < entsql.OpEQ || operator > entsql.OpLTE {
		p := entsql.P(func(*entsql.Builder) { panic(&queryExpressionError{}) })
		p.AddError(&queryExpressionError{})
		return p
	}
	var predicate *entsql.Predicate
	predicate = entsql.P(func(b *entsql.Builder) {
		b.Arg(left).WriteOp(operator).Arg(right)
		if err := b.Err(); err != nil {
			panic(&queryExpressionError{})
		}
	})
	return predicate
}

func Arithmetic(left any, operator entsql.Op, right any) entsql.Querier {
	if operator < entsql.OpAdd || operator > entsql.OpMod {
		return invalidExpression()
	}
	return expression(func(b *entsql.Builder) {
		b.WriteByte('(').Arg(left).WriteOp(operator).Arg(right).WriteByte(')')
	})
}

func Case(condition *entsql.Predicate, then, otherwise any) entsql.Querier {
	return expression(func(b *entsql.Builder) {
		b.WriteString("CASE WHEN ").Join(condition).WriteString(" THEN ").Arg(then).
			WriteString(" ELSE ").Arg(otherwise).WriteString(" END")
	})
}

func Filter(value entsql.Querier, condition *entsql.Predicate) entsql.Querier {
	return expression(func(b *entsql.Builder) {
		b.Join(value).WriteString(" FILTER (WHERE ").Join(condition).WriteByte(')')
	})
}

// JSONRows is a correlated JSON table expression for Selector.AppendFromExpr.
// Its payload is a column node, and its alias is an internal query identifier.
func JSONRows(column, alias string) entsql.Querier {
	if !queryIdentifier(column) || !queryIdentifier(alias) || strings.Contains(alias, ".") {
		return invalidExpression()
	}
	return expression(func(b *entsql.Builder) {
		b.WriteString("LATERAL ").Join(Call(JSONElements, Column(column))).
			WriteString(" WITH ORDINALITY AS ").Ident(alias).
			WriteByte('(').IdentComma("value", "ordinality").WriteByte(')')
	})
}

// BigInt converts JSON scalar text to the task's bigint identity type. There is
// deliberately no free-form SQL type or cast-string argument.
func BigInt(value any) entsql.Querier {
	return expression(func(b *entsql.Builder) {
		b.WriteByte('(').Arg(value).WriteString(")::bigint")
	})
}

// Ent's generic ExprFunc renders a clone and its Wrap does not propagate nested
// construction errors. Keep the dialect/argument state but report rendering
// errors on this node, so every execution adapter can reject them before I/O.
type queryExpression struct {
	entsql.Builder
	render func(*entsql.Builder)
}

func expression(render func(*entsql.Builder)) entsql.Querier {
	return &queryExpression{render: render}
}

func (q *queryExpression) Query() (string, []any) {
	if q.Err() != nil {
		panic(&queryExpressionError{})
	}
	var b entsql.Builder
	b.SetDialect(q.Dialect())
	b.SetTotal(q.Total())
	q.render(&b)
	if err := b.Err(); err != nil {
		panic(&queryExpressionError{})
	}
	return b.Query()
}

type queryExpressionError struct{}

func (*queryExpressionError) Error() string { return "unsupported structured query expression" }

func invalidExpression() entsql.Querier {
	q := &queryExpression{render: func(*entsql.Builder) {}}
	q.AddError(&queryExpressionError{})
	return q
}

func queryIdentifier(name string) bool {
	for _, part := range strings.Split(name, ".") {
		if strings.HasPrefix(part, `"`) && strings.HasSuffix(part, `"`) && len(part) >= 2 {
			part = part[1 : len(part)-1]
		}
		if part == "" {
			return false
		}
		for i, r := range part {
			if r != '_' && !(r >= 'a' && r <= 'z') && !(r >= 'A' && r <= 'Z') && !(i > 0 && r >= '0' && r <= '9') {
				return false
			}
		}
	}
	return true
}
