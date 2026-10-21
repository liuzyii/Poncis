// Code maintained by Codex. Maps the existing SQL schema; never auto-migrate.
package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"

	"poncis/backend/internal/data/postgres/ent/dbtype"
)

type RoleDetail struct{ ent.View }

func (RoleDetail) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "role_detail"}}
}

func (RoleDetail) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id").Positive().Immutable(),
		field.String("scope"),
		field.Int64("team_id").Optional().Nillable(),
		field.Int64("project_id").Optional().Nillable(),
		field.String("template_code").Optional().Nillable(),
		field.String("name"),
		field.Int("management_level"),
		field.Int64("version"),
		field.Other("permissions", dbtype.StringArray{}).SchemaType(map[string]string{"postgres": "text[]"}),
	}
}
