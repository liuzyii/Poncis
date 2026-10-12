// Code maintained by Codex. Maps the existing SQL schema; never auto-migrate.
package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
)

type File struct{ ent.Schema }

func (File) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "files"}}
}

func (File) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id").Positive().Immutable(),
		field.Int64("project_id"),
		field.Int64("parent_id").Optional().Nillable(),
		field.String("name"),
		field.String("display_name"),
		field.String("kind"),
		field.Int64("order_key").Optional(),
		field.Int64("active_version_id").Optional().Nillable(),
		field.Bool("archived").Optional(),
		field.Int64("version").Optional(),
	}
}
