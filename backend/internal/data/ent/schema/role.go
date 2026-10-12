// Code maintained by Codex. Maps the existing SQL schema; never auto-migrate.
package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
)

type Role struct{ ent.Schema }

func (Role) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "roles"}}
}

func (Role) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id").Positive().Immutable(),
		field.String("scope"),
		field.Int64("team_id").Optional().Nillable(),
		field.Int64("project_id").Optional().Nillable(),
		field.String("template_code").Optional().Nillable(),
		field.String("name"),
		field.Int("management_level"),
		field.Int64("version").Optional(),
	}
}
