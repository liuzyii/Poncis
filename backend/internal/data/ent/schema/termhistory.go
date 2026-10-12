package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
)

type TermHistory struct{ ent.Schema }

func (TermHistory) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "term_history"}}
}

func (TermHistory) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id").Positive().Immutable(),
		field.Int64("term_id"),
		field.String("source"),
		field.String("target"),
		field.String("tip"),
		field.String("editor_name"),
		field.Int64("term_version"),
		field.Time("recorded_at").Optional(),
	}
}
