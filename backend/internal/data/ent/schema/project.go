// Code maintained by Codex. Maps the existing SQL schema; never auto-migrate.
package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
)

type Project struct{ ent.Schema }

func (Project) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "project"}}
}

func (Project) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id").Positive().Immutable(),
		field.String("name"),
		field.String("description").Optional(),
		field.String("status").Optional(),
		field.Int64("version").Optional(),
		field.Int64("project_set_id"),
		field.Int64("created_at").Optional(),
	}
}
