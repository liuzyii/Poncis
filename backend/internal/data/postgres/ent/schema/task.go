// Code maintained by Codex. Maps initialization SQL; never auto-migrate.
package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
)

type Task struct{ ent.Schema }

func (Task) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "task"}}
}
func (Task) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id").Positive().Immutable(),
		field.String("status").Default("queued"), field.Int64("storage_bytes").NonNegative().Default(0),
		field.Int64("queued_at").Optional(), field.Int64("started_at").Optional().Nillable(), field.Int64("finished_at").Optional().Nillable(),
		field.Int64("run_id").Optional().Nillable(),
		field.Int("ordinal").Optional().Nillable(),
		field.Int64("project_id").Optional().Nillable(),
		field.Int64("page_id").Optional().Nillable(),
		field.String("display_name").Default(""),
		field.String("skip_reason").Optional().Nillable(),
	}
}
