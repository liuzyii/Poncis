// Code maintained by Codex. Maps the existing SQL schema; never auto-migrate.
package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
)

type SourceHistory struct{ ent.Schema }

func (SourceHistory) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "source_history"}}
}

func (SourceHistory) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id").Positive().Immutable(),
		field.Int64("source_id"),
		field.String("content"),
		field.Float("x").Optional().Nillable(),
		field.Float("y").Optional().Nillable(),
		field.String("position_type").Optional().Nillable(),
		field.Bool("line_break_after").Optional().Nillable(),
		field.Int64("source_version").Optional().Nillable(),
		field.String("editor_name"),
		field.Time("occurred_at").Optional().Nillable(),
		field.Time("recorded_at").Optional(),
	}
}
