package llm

import (
	"sort"
	"strconv"

	"poncis/backend/internal/biz/automation"
	"poncis/backend/internal/biz/editing"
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

func listSchema(name, key string, limit int, fields map[string]any) outputSchema {
	return outputSchema{Name: name, Type: "json_schema", Schema: objectSchema(map[string]any{
		key: map[string]any{"type": "array", "items": objectSchema(fields), "maxItems": limit},
	})}
}

func bodySchema() map[string]any {
	return map[string]any{"type": "string", "minLength": 1, "maxLength": editing.MaxBodyCharacters}
}

func sourceReferenceSchema(sources []automation.ProviderSource, allowNew bool) map[string]any {
	identities := make([]string, 0, len(sources)+1)
	for _, source := range sources {
		identities = append(identities, strconv.FormatInt(source.ID, 10))
	}
	if allowNew {
		identities = append(identities, "")
	}
	return map[string]any{"type": "string", "enum": identities}
}

func pageOutputSchema(sources []automation.ProviderSource) outputSchema {
	return listSchema("page_translation", "items", automation.MaxModelItems, map[string]any{
		"item_key":    map[string]any{"type": "string", "minLength": 1},
		"source_id":   sourceReferenceSchema(sources, false),
		"translation": bodySchema(),
	})
}

// Existing identities stay independent of insertion positions. The application
// owns the saved chain and numbering; only discoveries need placement anchors.
func recognitionOutputSchema(sources []automation.ProviderSource) outputSchema {
	position := objectSchema(map[string]any{
		"x":             map[string]any{"type": "number", "minimum": 0, "maximum": 1},
		"y":             map[string]any{"type": "number", "minimum": 0, "maximum": 1},
		"position_type": map[string]any{"type": "string", "enum": []string{"inside", "outside"}},
	})
	identity := sourceReferenceSchema(sources, false)
	if len(sources) == 0 {
		// An empty enum is not a valid schema. maxItems=0 prohibits any entry.
		identity = stringSchema()
	}
	return outputSchema{Name: "page_original", Type: "json_schema", Strict: true, Schema: objectSchema(map[string]any{
		"existing": map[string]any{"type": "array", "minItems": len(sources), "maxItems": len(sources), "items": objectSchema(map[string]any{
			"source_id": identity, "content": bodySchema(),
			"position": map[string]any{"anyOf": []any{position, map[string]any{"type": "null"}}},
		})},
		"discovered": map[string]any{"type": "array", "maxItems": max(0, automation.MaxModelItems-len(sources)), "items": objectSchema(map[string]any{
			"before_source_id": sourceReferenceSchema(sources, true), "content": bodySchema(),
			"x": position["properties"].(map[string]any)["x"], "y": position["properties"].(map[string]any)["y"],
			"position_type": position["properties"].(map[string]any)["position_type"],
		})},
	})}
}

func termOutputSchema() outputSchema {
	schema := listSchema("terminology", "terms", automation.MaxProposedTerms, map[string]any{
		"raw":         map[string]any{"type": "string", "minLength": 1, "maxLength": 40},
		"translation": map[string]any{"type": "string", "minLength": 1, "maxLength": 40},
		"tip":         map[string]any{"type": "string", "maxLength": 140},
		"type": map[string]any{"type": "integer", "enum": []int{
			terminology.TypePerson, terminology.TypePlace, terminology.TypeTime, terminology.TypeItem,
			terminology.TypeSkill, terminology.TypeEvent, terminology.TypeOther,
		}},
	})
	schema.Strict = true
	return schema
}

func checkOutputSchema(lines []automation.CheckLine) outputSchema {
	identities := make([]string, len(lines))
	for i, line := range lines {
		identities[i] = strconv.FormatInt(line.SourceID, 10)
	}
	return listSchema("text_check", "findings", automation.MaxCheckFindings, map[string]any{
		"source_id": map[string]any{"type": "string", "enum": identities}, "kind": map[string]any{"type": "string", "enum": []string{"term", "typo"}},
		"before": map[string]any{"type": "string", "minLength": 1}, "after": stringSchema(), "reason": stringSchema(),
	})
}
