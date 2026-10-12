// Code maintained by Codex. Maps the existing SQL schema; never auto-migrate.
package schema

import (
	"encoding/json"
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
)

type Project struct{ ent.Schema }

func (Project) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "projects"}}
}

func (Project) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id").Positive().Immutable(),
		field.String("name"),
		field.String("description").Optional(),
		field.String("source_title").Optional().Nillable(),
		field.String("target_title").Optional().Nillable(),
		field.String("status").Optional(),
		field.Int64("version").Optional(),
		field.Int64("project_set_id"),
		field.String("term_extract_token").Optional().Nillable(),
		field.Time("term_extract_started_at").Optional().Nillable(),
		field.String("last_term_extract_hash").Optional(),
		field.JSON("last_term_extract_result", json.RawMessage{}).Optional(),
		field.Time("created_at").Optional(),
	}
}
