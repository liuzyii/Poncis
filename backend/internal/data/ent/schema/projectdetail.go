// Code maintained by Codex. Maps the existing SQL schema; never auto-migrate.
package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
)

type ProjectDetail struct{ ent.View }

func (ProjectDetail) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "project_detail"}}
}

func (ProjectDetail) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id").Positive().Immutable(),
		field.String("name"),
		field.String("description"),
		field.String("status"),
		field.Int64("version"),
		field.Int64("project_set_id"),
		field.Int64("created_at"),
		field.Int64("team_id"),
		field.String("source_language"),
		field.String("target_language"),
		field.String("collection_label"),
	}
}
