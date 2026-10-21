// Code maintained by Codex. Maps the existing SQL schema; never auto-migrate.
package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
)

type ProjectUserEdit struct{ ent.View }

func (ProjectUserEdit) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "project_user_edit"}}
}

func (ProjectUserEdit) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("user_id"),
		field.Int64("project_id"),
		field.Int64("last_edited_at"),
	}
}
