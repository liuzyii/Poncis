// Code maintained by Codex. Maps the existing SQL schema; never auto-migrate.
package schema

import (
	"encoding/json"
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
)

type PrefillTask struct{ ent.Schema }

func (PrefillTask) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "prefill_tasks"}}
}

func (PrefillTask) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id").Positive().Immutable(),
		field.Int64("project_id"),
		field.Int64("file_version_id"),
		field.Int64("target_id"),
		field.Int64("initiated_by"),
		field.String("status").Optional(),
		field.JSON("input_json", json.RawMessage{}),
		field.JSON("result_json", json.RawMessage{}).Optional(),
		field.JSON("applied_items", json.RawMessage{}).Optional(),
		field.Int("filled_count").Optional(),
		field.Int("skipped_count").Optional(),
		field.String("request_key"),
		field.Int("attempt").Optional(),
		field.JSON("model_request_metadata", json.RawMessage{}).Optional(),
		field.String("error").Optional().Nillable(),
		field.Time("created_at").Optional(),
	}
}
