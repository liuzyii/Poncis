// Code maintained by Codex. Maps the existing SQL schema; never auto-migrate.
package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
)

type Target struct{ ent.Schema }

func (Target) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "targets"}}
}

func (Target) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id").Positive().Immutable(),
		field.Int64("project_id"),
		field.String("description").Optional(),
		field.Int64("version").Optional(),
	}
}
