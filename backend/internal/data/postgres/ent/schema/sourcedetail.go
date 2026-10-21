package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
)

type SourceDetail struct{ ent.View }

func (SourceDetail) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "source_detail"}}
}

func (SourceDetail) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id").Positive(),
		field.Int64("page_id"),
		field.Int64("project_id"),
		field.Int64("order").Positive(),
		field.String("raw"),
		field.Float("x").SchemaType(map[string]string{"postgres": "numeric(5,4)"}).Optional().Nillable(),
		field.Float("y").SchemaType(map[string]string{"postgres": "numeric(5,4)"}).Optional().Nillable(),
		field.String("position_type").Optional().Nillable(),
		field.String("requirement"),
	}
}
