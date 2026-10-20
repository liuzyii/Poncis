// Code maintained by Codex. Maps initialization SQL; never auto-migrate.
package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
)

type ExportRun struct{ ent.Schema }

func (ExportRun) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "export_run"}}
}
func (ExportRun) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id").StorageKey("run_id").Positive().Immutable(),
		field.String("mode"),
		field.String("format"),
		field.String("output_path").NotEmpty().Immutable(),
		field.Int64("artifact_asset_id").Optional().Nillable(),
	}
}
