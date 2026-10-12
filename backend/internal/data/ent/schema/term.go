// Code maintained by Codex. Maps the existing SQL schema; never auto-migrate.
package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
)

type Term struct{ ent.Schema }

func (Term) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "terms"}}
}

func (Term) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id").Positive().Immutable(),
		field.Int64("term_base_id"),
		field.String("source"),
		field.String("target"),
		field.String("tip").Optional(),
		field.Int("origin").Optional(),
		field.String("last_editor_name"),
		field.Time("edit_time").Optional(),
		field.Int64("version").Optional(),
		field.Time("created_at").Optional(),
	}
}
