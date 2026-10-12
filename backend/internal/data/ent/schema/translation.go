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
	return []schema.Annotation{entsql.Annotation{Table: "translations"}}
}

func (Translation) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id").Positive().Immutable(),
		field.Int64("project_id"),
		field.Int64("source_id"),
		field.Int64("target_id"),
		field.Int64("contributor_id"),
		field.String("content").Optional(),
		field.Bool("selected").Optional(),
		field.Int64("selector_id").Optional().Nillable(),
		field.Time("selected_at").Optional().Nillable(),
		field.Int64("source_text_version"),
		field.Int64("version").Optional(),
		field.Int64("updated_by").Optional().Nillable(),
		field.Time("created_at").Optional().Nillable(),
		field.Time("updated_at").Optional().Nillable(),
	}
}
