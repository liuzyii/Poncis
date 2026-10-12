// Code maintained by Codex. Maps the existing SQL schema; never auto-migrate.
package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
)

type Membership struct{ ent.Schema }

func (Membership) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "memberships"}}
}

func (Membership) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id").Positive().Immutable(),
		field.Int64("user_id"),
		field.Int64("team_id").Optional().Nillable(),
		field.Int64("project_id").Optional().Nillable(),
		field.Int64("role_id"),
		field.Bool("active").Optional(),
		field.Int64("version").Optional(),
	}
}
