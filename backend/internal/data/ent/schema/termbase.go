// Code maintained by Codex. Maps the existing SQL schema; never auto-migrate.
package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
)

type TermBase struct{ ent.Schema }

func (TermBase) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "term_bases"}}
}

func (TermBase) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id").Positive().Immutable(),
		field.Int64("project_set_id"),
		field.Time("edit_time").Optional(),
		field.Int64("version").Optional(),
	}
}
