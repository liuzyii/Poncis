// Code maintained by Codex. Maps initialization SQL; never auto-migrate.
package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
)

type WorkRun struct{ ent.Schema }

func (WorkRun) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "work_run"}}
}
func (WorkRun) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id").Positive().Immutable(),
		field.String("kind"),
		field.String("scope"),
		field.Int64("project_set_id"),
		field.Int64("project_id").Optional().Nillable(),
		field.Int64("page_id").Optional().Nillable(),
		field.Int64("initiated_by"), field.Int("retry_count").NonNegative().Default(0),
		field.Bool("cancelled").Default(false),
		field.Int64("created_at").Optional(),
	}
}
