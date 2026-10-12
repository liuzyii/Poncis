package llm

import "sort"

// Each capability has a closed wire contract, enforced by the provider and
// validated again against the captured business input before any write.
type outputSchema struct {
	Name   string         `json:"name"`
	Schema map[string]any `json:"schema"`
	Type   string         `json:"type"`
}

func objectSchema(fields map[string]any) map[string]any {
	required := make([]string, 0, len(fields))
	for key := range fields {
		required = append(required, key)
	}
	sort.Strings(required)
	return map[string]any{"type": "object", "properties": fields, "required": required, "additionalProperties": false}
}

func stringSchema() map[string]any { return map[string]any{"type": "string"} }

func listSchema(name, key string, fields map[string]any) outputSchema {
	return outputSchema{Name: name, Type: "json_schema", Schema: objectSchema(map[string]any{
		key: map[string]any{"type": "array", "items": objectSchema(fields)},
	})}
}

func pageOutputSchema(initial, analysis bool) outputSchema {
	fields := map[string]any{"item_key": stringSchema()}
	if !initial {
		fields["source_id"] = stringSchema()
	}
	if initial || analysis {
		fields["content"] = map[string]any{"type": "string", "minLength": 1}
		fields["x"] = map[string]any{"type": "number", "minimum": 0, "maximum": 1}
		fields["y"] = map[string]any{"type": "number", "minimum": 0, "maximum": 1}
		fields["position_type"] = map[string]any{"type": "string", "enum": []string{"inside", "outside"}}
	}
	name := "page_translation"
	if analysis {
		name = "page_original"
	} else {
		fields["translation"] = map[string]any{"type": "string", "minLength": 1}
	}
	return listSchema(name, "items", fields)
}

func termOutputSchema() outputSchema {
	return listSchema("terminology", "terms", map[string]any{"source": stringSchema(), "target": stringSchema(), "tip": stringSchema()})
}

func checkOutputSchema() outputSchema {
	return listSchema("text_check", "findings", map[string]any{
		"source_id": stringSchema(), "kind": map[string]any{"type": "string", "enum": []string{"term", "typo"}},
		"before": stringSchema(), "after": stringSchema(), "reason": stringSchema(),
	})
}
