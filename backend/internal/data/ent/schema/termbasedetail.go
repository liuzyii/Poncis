// Code maintained by Codex. Maps the existing SQL schema; never auto-migrate.
package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
)

type TermBaseDetail struct{ ent.View }

func (TermBaseDetail) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "term_base_details"}}
}

func (TermBaseDetail) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id").Positive().Immutable(),
		field.Int64("project_set_id"),
		field.String("source_language"),
		field.String("target_language"),
		field.Time("edit_time"),
		field.Int64("version"),
	}
}
