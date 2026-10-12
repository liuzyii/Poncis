// Code maintained by Codex. Maps the existing SQL schema; never auto-migrate.
package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
)

type JoinSetting struct{ ent.Schema }

func (JoinSetting) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "join_settings"}}
}

func (JoinSetting) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id").Positive().Immutable(),
		field.Int64("team_id").Positive(),
		field.String("policy"),
		field.Int64("version").Optional(),
	}
}
