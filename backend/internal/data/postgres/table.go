package postgres

import (
	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
)

// dataTable returns an aliased builder table already bound to PostgreSQL, so its
// C method yields the double-quoted qualified identifier the query nodes accept.
func Table(name, alias string) *entsql.SelectTable {
	table := entsql.Table(name).As(alias)
	table.SetDialect(dialect.Postgres)
	return table
}

// dataColumn returns one qualified column of an already chosen table alias. It
// never accepts caller input: every alias and column here is builder-owned.
func ColumnName(alias, column string) string {
	return Table(alias, alias).C(column)
}
