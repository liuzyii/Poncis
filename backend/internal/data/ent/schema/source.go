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
	return []schema.Annotation{entsql.Annotation{Table: "source"}}
}

func (Source) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id").Positive().Immutable(),
		field.Int64("page_id"),
		field.Int64("order").Positive(),
		field.String("raw").Optional(),
		field.Float("x").SchemaType(map[string]string{"postgres": "numeric(5,4)"}).Optional().Nillable(),
		field.Float("y").SchemaType(map[string]string{"postgres": "numeric(5,4)"}).Optional().Nillable(),
		field.String("position_type").Optional().Nillable(),
	}
}
