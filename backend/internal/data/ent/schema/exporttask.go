// Code maintained by Codex. Maps the existing SQL schema; never auto-migrate.
package schema

import (
	"encoding/json"
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
)

type ExportTask struct{ ent.Schema }

func (ExportTask) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "export_tasks"}}
}

func (ExportTask) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id").Positive().Immutable(),
		field.Int64("project_id"),
		field.Int64("target_id"),
		field.Int64("scope_file_id").Optional().Nillable(),
		field.String("mode"),
		field.String("format"),
		field.JSON("input_snapshot_json", json.RawMessage{}),
		field.String("status").Optional(),
		field.Int64("artifact_asset_id").Optional().Nillable(),
		field.Int64("created_by"),
		field.String("error").Optional().Nillable(),
		field.String("request_key"),
		field.Time("created_at").Optional(),
	}
}
