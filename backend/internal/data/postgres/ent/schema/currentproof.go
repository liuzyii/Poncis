package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
)

type CurrentProof struct{ ent.View }

func (CurrentProof) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "current_proof"}}
}

func (CurrentProof) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id").Positive(),
		field.Int64("source_id"),
		field.Int64("project_id"),
		field.String("content"),
		field.Int64("created_by").Optional().Nillable(),
		field.String("creator_name"),
		field.Int64("created_at").Optional().Nillable(),
	}
}
