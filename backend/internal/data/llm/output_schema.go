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

// Identity coverage and captured positions are validated against the actual input after decoding.
// The provider may reference captured identities or use the empty string for new entries.
func recognitionOutputSchema(sources []automation.ProviderSource) outputSchema {
	fields := map[string]any{
		"content":       bodySchema(),
		"x":             map[string]any{"type": "number", "minimum": 0, "maximum": 1},
		"y":             map[string]any{"type": "number", "minimum": 0, "maximum": 1},
		"position_type": map[string]any{"type": "string", "enum": []string{"inside", "outside"}},
		"order":         map[string]any{"type": "integer", "minimum": 1},
		"source_id":     sourceReferenceSchema(sources, true),
	}
	schema := listSchema("page_original", "items", automation.MaxModelItems, fields)
	schema.Strict = true
	return schema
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
