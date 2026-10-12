// Code maintained by Codex. Maps the existing SQL schema; never auto-migrate.
package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
)

type TranslationHistory struct{ ent.Schema }

func (TranslationHistory) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "translation_history"}}
}

func (TranslationHistory) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id").Positive().Immutable(),
		field.Int64("translation_id"),
		field.String("content"),
		field.Bool("selected").Optional().Nillable(),
		field.Int64("translation_version").Optional().Nillable(),
		field.String("editor_name"),
		field.Time("occurred_at").Optional().Nillable(),
		field.Time("recorded_at").Optional(),
		field.Int64("task_id").Optional().Nillable(),
	}
}
