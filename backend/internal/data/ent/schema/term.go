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
	return []schema.Annotation{entsql.Annotation{Table: "term"}}
}

func (Term) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id").Positive().Immutable(),
		field.Int64("term_base_id"),
		field.String("source"),
		field.String("target"),
		field.String("tip").Optional(),
		field.Int("type").Default(999),
		field.String("source_project_name").Optional().Immutable(),
		field.Int64("created_by").Optional().Nillable(),
		field.String("creator_name").Optional(),
		field.Int64("created_at").Optional(),
	}
}
