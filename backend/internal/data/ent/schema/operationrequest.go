// Code maintained by Codex. Maps the existing SQL schema; never auto-migrate.
package schema

import (
	"encoding/json"
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
)

type OperationRequest struct{ ent.View }

func (OperationRequest) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "operation_requests"}}
}

func (OperationRequest) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("project_id"),
		field.Int64("user_id"),
		field.String("kind"),
		field.String("request_key"),
		field.String("input_hash"),
		field.JSON("result_json", json.RawMessage{}),
		field.Time("created_at").Optional(),
	}
}
