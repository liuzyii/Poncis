// Code maintained by Codex. Maps the existing SQL schema; never auto-migrate.
package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
)

type MembershipRequestDetail struct{ ent.View }

func (MembershipRequestDetail) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "membership_request_detail"}}
}

func (MembershipRequestDetail) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id").Positive().Immutable(),
		field.String("kind"),
		field.Int64("team_id").Positive(),
		field.Int64("user_id"),
		field.Int64("created_by"),
		field.Int64("role_id").Optional().Nillable(),
		field.String("status"),
		field.Int64("version"),
		field.Int64("created_at"),
		field.Int64("expires_at"),
		field.Int64("decided_at").Optional().Nillable(),
		field.String("user_name"),
		field.String("creator_name"),
		field.String("scope_name"),
		field.String("role_name").Optional().Nillable(),
	}
}
