// Code maintained by Codex. Maps the existing SQL schema; never auto-migrate.
package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
)

type User struct{ ent.Schema }

func (User) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "users"}}
}

func (User) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id").Positive().Immutable(),
		field.String("name"),
		field.String("email"),
		field.String("password_hash"),
		field.String("password_scheme").Optional(),
		field.Bool("needs_reset").Optional(),
		field.Bool("disabled").Optional(),
		field.Bool("admin").Optional(),
		field.Bool("is_placeholder").Optional(),
		field.Int64("avatar_asset_id").Optional().Nillable(),
		field.Time("created_at").Optional(),
	}
}
