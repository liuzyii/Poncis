// Code maintained by Codex. Maps the existing SQL schema; never auto-migrate.
package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
)

type Asset struct{ ent.Schema }

func (Asset) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "assets"}}
}

func (Asset) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id").Positive().Immutable(),
		field.Int64("project_id").Optional().Nillable(),
		field.Int64("team_id").Optional().Nillable(),
		field.Int64("user_id").Optional().Nillable(),
		field.String("purpose"),
		field.String("name"),
		field.String("display_name"),
		field.String("oss_region"),
		field.String("oss_bucket"),
		field.String("oss_key"),
		field.String("oss_version_id").Optional().Nillable(),
		field.Int64("size_bytes").Optional().Nillable(),
		field.String("content_type").Optional().Nillable(),
		field.Int("width").Optional().Nillable(),
		field.Int("height").Optional().Nillable(),
		field.String("checksum").Optional().Nillable(),
		field.String("status"),
		field.String("access_state").Optional(),
		field.String("unavailable_reason").Optional().Nillable(),
		field.String("retention").Optional(),
		field.Time("created_at").Optional(),
		field.String("operation_key").Optional().Nillable(),
	}
}
