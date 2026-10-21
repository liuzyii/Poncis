package llm

import (
	"sort"

	"poncis/backend/internal/biz/automation"
	"poncis/backend/internal/biz/terminology"
)

// Each capability declares a closed wire contract for the provider and validates its actual
// answer against the captured business input before any write.
type outputSchema struct {
	Name   string         `json:"name"`
	Schema map[string]any `json:"schema"`
	Type   string         `json:"type"`
	Strict bool           `json:"strict,omitempty"`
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

func pageOutputSchema() outputSchema {
	return listSchema("page_translation", "items", map[string]any{
		"item_key":    map[string]any{"type": "string", "minLength": 1},
		"source_id":   stringSchema(),
		"translation": map[string]any{"type": "string", "minLength": 1},
	})
}

// Identity coverage and captured positions are validated against the actual input after decoding.
// One flat shape keeps the visual transcription independent of per-page schema construction.
func recognitionOutputSchema() outputSchema {
	fields := map[string]any{
		"content":       map[string]any{"type": "string"},
		"x":             map[string]any{"type": "number", "minimum": 0, "maximum": 1},
		"y":             map[string]any{"type": "number", "minimum": 0, "maximum": 1},
		"position_type": map[string]any{"type": "string", "enum": []string{"inside", "outside"}},
		"order":         map[string]any{"type": "integer", "minimum": 1},
		"source_id":     stringSchema(),
	}
	schema := listSchema("page_original", "items", fields)
	schema.Strict = true
	return schema
}

func termOutputSchema() outputSchema {
	schema := listSchema("terminology", "terms", map[string]any{
		"raw":         map[string]any{"type": "string", "minLength": 1, "maxLength": 40},
		"translation": map[string]any{"type": "string", "minLength": 1, "maxLength": 40},
		"tip":         map[string]any{"type": "string", "maxLength": 140},
		"type": map[string]any{"type": "integer", "enum": []int{
			terminology.TypePerson, terminology.TypePlace, terminology.TypeTime, terminology.TypeItem,
			terminology.TypeSkill, terminology.TypeEvent, terminology.TypeOther,
		}},
	})
	schema.Schema["properties"].(map[string]any)["terms"].(map[string]any)["maxItems"] = automation.MaxProposedTerms
	schema.Strict = true
	return schema
}

func checkOutputSchema() outputSchema {
	return listSchema("text_check", "findings", map[string]any{
		"source_id": stringSchema(), "kind": map[string]any{"type": "string", "enum": []string{"term", "typo"}},
		"before": stringSchema(), "after": stringSchema(), "reason": stringSchema(),
	})
}
