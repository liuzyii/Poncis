package llm

import (
	"reflect"
	"testing"

	"poncis/backend/internal/biz/automation"
	"poncis/backend/internal/biz/editing"
)

func TestPageOutputIdentitiesFollowOnlyThisRequest(t *testing.T) {
	sources := []automation.ProviderSource{{ID: 9007199254740993}, {ID: 18829}}
	identities := func(schema outputSchema, array, key string) []string {
		fields := schema.Schema["properties"].(map[string]any)[array].(map[string]any)["items"].(map[string]any)["properties"].(map[string]any)
		return fields[key].(map[string]any)["enum"].([]string)
	}
	recognition := recognitionOutputSchema(sources)
	if got := identities(recognition, "existing", "source_id"); !reflect.DeepEqual(got, []string{"9007199254740993", "18829"}) {
		t.Fatal("recognition permits invented saved IDs", got)
	}
	if got := identities(recognition, "discovered", "before_source_id"); !reflect.DeepEqual(got, []string{"9007199254740993", "18829", ""}) {
		t.Fatal("discoveries cannot target every saved anchor and page end", got)
	}
	if got := identities(pageOutputSchema(sources), "items", "source_id"); !reflect.DeepEqual(got, []string{"9007199254740993", "18829"}) {
		t.Fatal("translation permits new entries or loses exact database identities", got)
	}
	if got := identities(recognitionOutputSchema(nil), "discovered", "before_source_id"); !reflect.DeepEqual(got, []string{""}) {
		t.Fatal("an empty image page cannot introduce its first entry", got)
	}
	empty := recognitionOutputSchema(nil).Schema["properties"].(map[string]any)["existing"].(map[string]any)
	if empty["minItems"] != 0 || empty["maxItems"] != 0 {
		t.Fatal("empty page permits invented saved entries", empty)
	}
	other := recognitionOutputSchema([]automation.ProviderSource{{ID: 31}})
	identities(other, "existing", "source_id")[0] = "changed"
	if got := identities(recognition, "existing", "source_id"); !reflect.DeepEqual(got, []string{"9007199254740993", "18829"}) || sources[0].ID != 9007199254740993 {
		t.Fatal("another request mutated the schema or caller identities", got, sources)
	}
}

func TestOutputSchemasRespectBusinessCapacities(t *testing.T) {
	recognition := recognitionOutputSchema([]automation.ProviderSource{{ID: 7}})
	for _, row := range []struct {
		schema      outputSchema
		array, text string
		limit       int
	}{
		{recognition, "existing", "content", 1},
		{recognition, "discovered", "content", automation.MaxModelItems - 1},
		{pageOutputSchema(nil), "items", "translation", automation.MaxModelItems},
	} {
		items := row.schema.Schema["properties"].(map[string]any)[row.array].(map[string]any)
		if items["maxItems"] != row.limit {
			t.Fatal("page result can exceed the supported item count", items)
		}
		fields := items["items"].(map[string]any)["properties"].(map[string]any)
		body := fields[row.text].(map[string]any)
		if body["minLength"] != 1 || body["maxLength"] != editing.MaxBodyCharacters {
			t.Fatal("provider text cannot satisfy the saved body contract", body)
		}
	}
	check := checkOutputSchema([]automation.CheckLine{{SourceID: 9007199254740993}})
	findings := check.Schema["properties"].(map[string]any)["findings"].(map[string]any)
	fields := findings["items"].(map[string]any)["properties"].(map[string]any)
	if findings["maxItems"] != automation.MaxCheckFindings || fields["before"].(map[string]any)["minLength"] != 1 || fields["after"].(map[string]any)["minLength"] != nil || fields["reason"].(map[string]any)["minLength"] != nil {
		t.Fatal("text check cannot return a deletion or violates the finding contract", findings)
	}
	if !reflect.DeepEqual(fields["source_id"].(map[string]any)["enum"], []string{"9007199254740993"}) {
		t.Fatal("text check permits references outside its actual input", fields)
	}
}
