// Code maintained by Codex. Maps initialization SQL; never auto-migrate.
package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
)

type AnalysisRun struct{ ent.Schema }

func (AnalysisRun) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "analysis_run"}}
}
func (AnalysisRun) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id").StorageKey("run_id").Positive().Immutable(),
		field.String("mode").Default(""),
	}
}
