// Code maintained by Codex. Maps the existing SQL schema; never auto-migrate.
package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
)

type Translation struct{ ent.Schema }

func (Translation) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "translation"}}
}

func (Translation) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id").Positive().Immutable(),
		field.Int64("source_id"),
		field.String("content").Optional(),
		field.Int64("created_by").Optional().Nillable(),
		field.String("creator_name").Optional(),
		field.Int64("created_at").Optional().Nillable(),
	}
}
