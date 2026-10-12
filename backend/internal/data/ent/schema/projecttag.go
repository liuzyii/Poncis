// Code maintained by Codex. Maps the existing SQL schema; never auto-migrate.
package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
)

type ProjectTag struct{ ent.View }

func (ProjectTag) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "project_tags"}}
}

func (ProjectTag) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("project_id"),
		field.String("tag"),
	}
}
