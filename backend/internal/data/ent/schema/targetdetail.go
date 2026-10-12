// Code maintained by Codex. Maps the existing SQL schema; never auto-migrate.
package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
)

type TargetDetail struct{ ent.View }

func (TargetDetail) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "target_details"}}
}

func (TargetDetail) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id").Positive().Immutable(),
		field.Int64("project_id"),
		field.String("description"),
		field.Int64("version"),
		field.String("language_code"),
	}
}
