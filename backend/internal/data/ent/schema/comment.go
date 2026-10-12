// Code maintained by Codex. Maps the existing SQL schema; never auto-migrate.
package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
)

type Comment struct{ ent.Schema }

func (Comment) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "comments"}}
}

func (Comment) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id").Positive().Immutable(),
		field.Int64("source_id"),
		field.Int64("project_id"),
		field.Int64("target_id").Optional().Nillable(),
		field.String("content"),
		field.Int64("user_id").Optional().Nillable(),
		field.Time("created_at").Optional(),
		field.Time("updated_at").Optional(),
		field.Int64("version").Optional(),
	}
}
