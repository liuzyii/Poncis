// Code maintained by Codex. Maps the existing SQL schema; never auto-migrate.
package schema

import (
	"encoding/json"
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
)

type AnalysisTask struct{ ent.Schema }

func (AnalysisTask) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "analysis_tasks"}}
}

func (AnalysisTask) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id").Positive().Immutable(),
		field.Int64("project_id"),
		field.Int64("file_id"),
		field.Int64("file_version_id"),
		field.Int64("initiated_by"),
		field.JSON("arguments", json.RawMessage{}),
		field.JSON("input_json", json.RawMessage{}),
		field.JSON("result_json", json.RawMessage{}).Optional(),
		field.JSON("applied_items", json.RawMessage{}).Optional(),
		field.JSON("model_request_metadata", json.RawMessage{}).Optional(),
		field.String("status").Optional(),
		field.Int("filled_count").Optional(),
		field.Int("skipped_count").Optional(),
		field.String("error").Optional().Nillable(),
		field.Time("created_at").Optional(),
	}
}
