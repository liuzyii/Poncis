// Code maintained by Codex. Maps the existing SQL schema; never auto-migrate.
package schema

import (
	"encoding/json"
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"poncis/backend/internal/data/ent/dbtype"
)

type ProjectDetail struct{ ent.View }

func (ProjectDetail) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "project_details"}}
}

func (ProjectDetail) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id").Positive().Immutable(),
		field.String("name"),
		field.String("description"),
		field.String("source_title").Optional().Nillable(),
		field.String("target_title").Optional().Nillable(),
		field.String("status"),
		field.Int64("version"),
		field.Int64("project_set_id"),
		field.String("term_extract_token").Optional().Nillable(),
		field.Time("term_extract_started_at").Optional().Nillable(),
		field.String("last_term_extract_hash").Optional().Nillable(),
		field.JSON("last_term_extract_result", json.RawMessage{}).Optional(),
		field.Time("created_at"),
		field.Int64("team_id"),
		field.String("source_language"),
		field.String("collection_label"),
		field.Other("tags", dbtype.StringArray{}).SchemaType(map[string]string{"postgres": "text[]"}),
	}
}
