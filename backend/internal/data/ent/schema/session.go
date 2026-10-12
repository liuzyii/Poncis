// Code maintained by Codex. Maps the existing SQL schema; never auto-migrate.
package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
)

type Session struct{ ent.Schema }

func (Session) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "sessions"}}
}

func (Session) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id").Positive().Immutable(),
		field.Bytes("token_hash").Unique().Immutable(),
		field.Int64("user_id"),
		field.Time("expires_at"),
		field.Time("created_at").Optional(),
	}
}
