// Code maintained by Codex. Maps the existing SQL schema; never auto-migrate.
package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
)

type Source struct{ ent.Schema }

func (Source) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "sources"}}
}

func (Source) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id").Positive().Immutable(),
		field.Int64("file_version_id"),
		field.Int64("project_id"),
		field.Int64("order_key").Optional(),
		field.String("content").Optional(),
		field.Float("x").Optional().Nillable(),
		field.Float("y").Optional().Nillable(),
		field.String("position_type").Optional().Nillable(),
		field.Bool("line_break_after").Optional().Nillable(),
		field.String("requirement").Optional(),
		field.Bool("archived").Optional(),
		field.Int64("text_version").Optional(),
		field.Int64("version").Optional(),
	}
}
