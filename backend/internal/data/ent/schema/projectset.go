// Code maintained by Codex. Maps the existing SQL schema; never auto-migrate.
package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
)

type ProjectSet struct{ ent.Schema }

func (ProjectSet) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "project_sets"}}
}

func (ProjectSet) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id").Positive().Immutable(),
		field.Int64("team_id"),
		field.String("name"),
		field.String("description").Optional(),
		field.String("source_language"),
		field.Int64("version").Optional(),
		field.String("target_language"),
	}
}
