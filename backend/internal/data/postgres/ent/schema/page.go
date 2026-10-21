// Code maintained by Codex. Maps the existing SQL schema; never auto-migrate.
package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
)

type Page struct{ ent.Schema }

func (Page) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "page"}}
}

func (Page) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id").Positive().Immutable(),
		field.Int64("project_id"),
		field.String("name"),
		field.String("display_name"),
		field.String("kind"),
		field.Int64("order_key").Optional(),
		field.Int64("asset_id").Optional().Nillable(),
	}
}
