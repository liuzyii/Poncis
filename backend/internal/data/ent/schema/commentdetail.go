package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
)

type CommentDetail struct{ ent.View }

func (CommentDetail) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "comment_detail"}}
}

func (CommentDetail) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id").Positive(),
		field.Int64("source_id"),
		field.Int64("project_id"),
		field.String("content"),
		field.Int64("user_id").Optional().Nillable(),
		field.Int64("created_at"),
		field.Int64("version"),
	}
}
