package llm

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"poncis/backend/internal/biz/automation"
	"poncis/backend/internal/biz/editing"
)

func TestPageOutputIdentitiesFollowOnlyThisRequest(t *testing.T) {
	sources := []automation.ProviderSource{{ID: 9007199254740993}, {ID: 18829}}
	translation := pageOutputSchema(sources).Schema["properties"].(map[string]any)["items"].(map[string]any)["items"].(map[string]any)["properties"].(map[string]any)
	if got := translation["source_id"].(map[string]any)["enum"]; !reflect.DeepEqual(got, []string{"9007199254740993", "18829"}) {
		t.Fatal("translation identities changed", got)
	}
	recognition := recognitionOutputSchema()
	properties := recognition.Schema["properties"].(map[string]any)
	entry := properties["items"].(map[string]any)["items"].(map[string]any)
	if !recognition.Strict || len(properties) != 1 || !reflect.DeepEqual(entry["required"], []string{"content", "position_type", "x", "y"}) || entry["additionalProperties"] != false {
		t.Fatal("initialization contract exposes unrelated tasks or optional positioning", recognition)
	}
	raw, err := json.Marshal(recognition)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"9007199254740993", "source_id", `"order"`, `"before"`, `"targets"`, `"originals"`, `"positions"`} {
		if strings.Contains(string(raw), forbidden) {
			t.Fatal("recognition schema exposes saved structure", forbidden, string(raw))
		}
	}
}

func TestOutputSchemasRespectBusinessCapacities(t *testing.T) {
	for _, row := range []struct {
		schema      outputSchema
		array, text string
		limit       int
	}{
		{recognitionOutputSchema(), "items", "content", automation.MaxModelItems},
		{pageOutputSchema(nil), "items", "translation", automation.MaxModelItems},
	} {
		items := row.schema.Schema["properties"].(map[string]any)[row.array].(map[string]any)
		if items["maxItems"] != row.limit {
			t.Fatal("page result exceeds supported count", items)
		}
		fields := items["items"].(map[string]any)["properties"].(map[string]any)
		body := fields[row.text].(map[string]any)
		if body["minLength"] != 1 || body["maxLength"] != editing.MaxBodyCharacters {
			t.Fatal("provider text cannot satisfy body contract", body)
		}
	}
	check := checkOutputSchema([]automation.CheckLine{{SourceID: 9007199254740993}})
	findings := check.Schema["properties"].(map[string]any)["findings"].(map[string]any)
	fields := findings["items"].(map[string]any)["properties"].(map[string]any)
	if findings["maxItems"] != automation.MaxCheckFindings || fields["before"].(map[string]any)["minLength"] != 1 || fields["after"].(map[string]any)["minLength"] != nil || fields["reason"].(map[string]any)["minLength"] != nil {
		t.Fatal("text check cannot return deletion or violates bounds", findings)
	}
	if !reflect.DeepEqual(fields["source_id"].(map[string]any)["enum"], []string{"9007199254740993"}) {
		t.Fatal("text check permits references outside actual input", fields)
	}
}
