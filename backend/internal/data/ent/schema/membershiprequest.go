// Code maintained by Codex. Maps the existing SQL schema; never auto-migrate.
package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
)

type MembershipRequest struct{ ent.Schema }

func (MembershipRequest) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "membership_requests"}}
}

func (MembershipRequest) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id").Positive().Immutable(),
		field.String("kind"),
		field.Int64("team_id").Positive(),
		field.Int64("user_id"),
		field.Int64("created_by"),
		field.String("creator_name_snapshot").Default("").Immutable(),
		field.Int64("role_id").Optional().Nillable(),
		field.String("status").Optional(),
		field.Int64("version").Optional(),
		field.Time("created_at").Optional(),
		field.Time("expires_at"),
		field.Int64("decided_by").Optional().Nillable(),
		field.Time("decided_at").Optional().Nillable(),
	}
}
