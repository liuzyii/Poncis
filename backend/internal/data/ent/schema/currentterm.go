package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
)

type CurrentTerm struct{ ent.View }

func (CurrentTerm) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "current_term"}}
}

func (CurrentTerm) Fields() []ent.Field { return Term{}.Fields() }
