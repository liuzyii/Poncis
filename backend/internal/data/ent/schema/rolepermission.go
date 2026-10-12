// Code maintained by Codex. Maps the existing SQL schema; never auto-migrate.
package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
)

type RolePermission struct{ ent.View }

func (RolePermission) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "role_permissions"}}
}

func (RolePermission) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("role_id"),
		field.String("permission"),
	}
}
