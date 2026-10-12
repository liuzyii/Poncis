// Code maintained by Codex. Maps the existing SQL schema; never auto-migrate.
package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
)

type FileVersion struct{ ent.Schema }

func (FileVersion) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "file_versions"}}
}

func (FileVersion) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id").Positive().Immutable(),
		field.Int64("file_id"),
		field.Int64("project_id"),
		field.Int("version_no"),
		field.Int64("previous_version_id").Optional().Nillable(),
		field.Int64("asset_id").Optional().Nillable(),
		field.Int64("source_set_version").Optional(),
		field.Bool("no_text").Optional(),
		field.Time("created_at").Optional().Nillable(),
	}
}
