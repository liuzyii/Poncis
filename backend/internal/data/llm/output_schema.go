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

func sourceReferenceSchema(sources []automation.ProviderSource) map[string]any {
	identities := make([]string, 0, len(sources))
	for _, source := range sources {
		identities = append(identities, strconv.FormatInt(source.ID, 10))
	}
	return map[string]any{"type": "string", "enum": identities}
}

func pageOutputSchema(sources []automation.ProviderSource) outputSchema {
	return listSchema("page_translation", "items", automation.MaxModelItems, map[string]any{
		"item_key":    map[string]any{"type": "string", "minLength": 1},
		"source_id":   sourceReferenceSchema(sources),
		"translation": bodySchema(),
	})
}

func recognitionOutputSchema() outputSchema {
	schema := listSchema("page_original", "items", automation.MaxModelItems, map[string]any{
		"content": bodySchema(), "x": coordinateSchema(), "y": coordinateSchema(),
		"position_type": positionTypeSchema(),
	})
	schema.Strict = true
	return schema
}
func coordinateSchema() map[string]any {
	return map[string]any{"type": "number", "minimum": 0, "maximum": 1}
}

func positionTypeSchema() map[string]any {
	return map[string]any{"type": "string", "enum": []string{"inside", "outside"}}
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
	identities := []string{}
	known := map[int64]bool{}
	for _, line := range lines {
		if !known[line.SourceID] {
			identities = append(identities, strconv.FormatInt(line.SourceID, 10))
			known[line.SourceID] = true
		}
	}
	return listSchema("text_check", "findings", automation.MaxCheckFindings, map[string]any{
		"source_id": map[string]any{"type": "string", "enum": identities}, "kind": map[string]any{"type": "string", "enum": []string{"term", "typo"}},
		"field":  map[string]any{"type": "string", "enum": []string{automation.CheckTranslation, automation.CheckProof}},
		"before": map[string]any{"type": "string", "minLength": 1}, "after": stringSchema(), "reason": stringSchema(),
	})
}
