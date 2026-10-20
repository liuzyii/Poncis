// Code maintained by Codex. Maps initialization SQL; never auto-migrate.
package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
)

type TaskItem struct{ ent.Schema }

func (TaskItem) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "task_item"}}
}
func (TaskItem) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id").Positive().Immutable(),
		field.Int64("run_id").Positive().Immutable(),
		field.Int64("task_id").Positive(),
		field.Int("ordinal").NonNegative(),
		field.Int64("project_id").Positive(),
		field.Int64("page_id").Optional().Nillable(),
		field.String("display_name").Default(""),
		field.String("skip_reason").Optional().Nillable(),
	}
}
