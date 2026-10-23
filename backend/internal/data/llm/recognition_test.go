package llm

import (
	"encoding/json"
	"errors"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"poncis/backend/internal/biz/automation"
	"poncis/backend/internal/biz/editing"
)

func TestRecognitionAssemblesHeadMiddleTailWithoutRenumberingByModel(t *testing.T) {
	// Neither IDs, the input slice nor returned existing entries define reading order.
	sources := []automation.ProviderSource{
		{ID: 7, Order: 30, X: new(0.31), Y: new(0.41), PositionType: new("inside")},
		{ID: 9007199254740993, Order: 10, X: new(0.123456), PositionType: new("outside")},
		{ID: 9, Order: 20},
	}
	answer := `{"existing":[
		{"source_id":"7","content":"C","position":null},
		{"source_id":"9","content":"B","position":{"x":0.2,"y":0.3,"position_type":"inside"}},
		{"source_id":"9007199254740993","content":"A","position":{"x":0.8,"y":0.4,"position_type":"inside"}}
	],"discovered":[
		{"before_source_id":"","content":"T","x":1,"y":1,"position_type":"outside"},
		{"before_source_id":"7","content":"N1","x":0.2,"y":0.3,"position_type":"inside"},
		{"before_source_id":"9007199254740993","content":"H","x":0,"y":0,"position_type":"outside"},
		{"before_source_id":"7","content":"N2","x":0.4,"y":0.5,"position_type":"inside"}
	]}`
	result, err := decodeRecognitionAnswer(answer, sources)
	if err != nil {
		t.Fatal(err)
	}
	var contents []string
	var identities []int64
	for index, item := range result.Items {
		contents = append(contents, *item.Content)
		id := int64(0)
		wantKey := "new:" + strconv.Itoa(index)
		if item.SourceID != nil {
			id = *item.SourceID
			wantKey = "existing:" + strconv.FormatInt(id, 10)
		}
		identities = append(identities, id)
		if item.Order == nil || *item.Order != int64(index+1) || item.ItemKey != wantKey {
			t.Fatal("program did not assign a complete canonical order and keys", result)
		}
	}
	if !reflect.DeepEqual(contents, []string{"H", "A", "B", "N1", "N2", "C", "T"}) || !reflect.DeepEqual(identities, []int64{0, 9007199254740993, 9, 0, 0, 7, 0}) {
		t.Fatal("insertions moved old entries or lost same-anchor sequence", contents, identities)
	}
	if *result.Items[1].X != 0.123456 || *result.Items[1].Y != 0.4 || *result.Items[1].PositionType != "outside" || *result.Items[5].X != 0.31 {
		t.Fatal("existing positioning was overwritten instead of filling only missing fields", result)
	}
	if sources[0].ID != 7 || sources[1].Y != nil || *sources[1].X != 0.123456 || *sources[1].PositionType != "outside" {
		t.Fatal("recognition mutated the captured input", sources)
	}
}

func TestRecognitionRejectsInvalidProtocolWithoutPartialResult(t *testing.T) {
	sources := []automation.ProviderSource{{ID: 7, Order: 1, X: new(0.2), Y: new(0.3), PositionType: new("inside")}}
	existing := `{"source_id":"7","content":"private original","position":null}`
	discovery := `{"before_source_id":"","content":"new","x":0.4,"y":0.5,"position_type":"outside"}`
	wrap := func(old, discovered string) string {
		return `{"existing":[` + old + `],"discovered":[` + discovered + `]}`
	}
	for _, row := range []struct{ name, answer, strategy string }{
		{"missing arrays", `{}`, ""},
		{"null arrays", `{"existing":null,"discovered":[]}`, ""},
		{"missing discovery array", `{"existing":[]}`, ""},
		{"null existing entry", wrap(`null`, ""), ""},
		{"null discovery entry", wrap(existing, `null`), ""},
		{"missing old source", wrap("", discovery), "source_reference"},
		{"duplicate old source", wrap(existing+","+existing, ""), "source_reference"},
		{"unknown old source", wrap(strings.Replace(existing, `"7"`, `"9"`, 1), ""), "source_reference"},
		{"numeric identity", wrap(strings.Replace(existing, `"7"`, `7`, 1), ""), ""},
		{"padded identity", wrap(strings.Replace(existing, `"7"`, `"07"`, 1), ""), ""},
		{"new identity in existing", wrap(strings.Replace(existing, `"7"`, `""`, 1), ""), ""},
		{"blank existing", wrap(strings.Replace(existing, `private original`, ` \n\t`, 1), ""), "original_text"},
		{"null existing content", wrap(strings.Replace(existing, `"private original"`, `null`, 1), ""), "original_text"},
		{"missing existing content", wrap(`{"source_id":"7","position":null}`, ""), "original_text"},
		{"missing existing position", wrap(`{"source_id":"7","content":"private original"}`, ""), "source_position"},
		{"rewriting fixed positioning", wrap(strings.Replace(existing, `null`, `{"x":0.8,"y":0.9,"position_type":"outside"}`, 1), ""), "source_position"},
		{"unknown anchor", wrap(existing, strings.Replace(discovery, `"before_source_id":""`, `"before_source_id":"9"`, 1)), "reading_order"},
		{"missing anchor", wrap(existing, strings.Replace(discovery, `"before_source_id":"",`, ``, 1)), ""},
		{"null anchor", wrap(existing, strings.Replace(discovery, `"before_source_id":""`, `"before_source_id":null`, 1)), ""},
		{"blank discovery", wrap(existing, strings.Replace(discovery, `"new"`, `" "`, 1)), "original_text"},
		{"missing discovery x", wrap(existing, strings.Replace(discovery, `"x":0.4,`, ``, 1)), "source_position"},
		{"null discovery y", wrap(existing, strings.Replace(discovery, `"y":0.5`, `"y":null`, 1)), "source_position"},
		{"out of range before rounding", wrap(existing, strings.Replace(discovery, `"x":0.4`, `"x":1.00004`, 1)), "source_position"},
		{"negative coordinate", wrap(existing, strings.Replace(discovery, `"y":0.5`, `"y":-0.1`, 1)), "source_position"},
		{"wrong coordinate type", wrap(existing, strings.Replace(discovery, `"x":0.4`, `"x":"0.4"`, 1)), ""},
		{"unknown position type", wrap(existing, strings.Replace(discovery, `"outside"`, `"dialogue"`, 1)), "source_position"},
		{"oversized unicode text", wrap(strings.Replace(existing, `private original`, strings.Repeat("字", editing.MaxBodyCharacters+1), 1), ""), "original_text"},
		{"model numbering forbidden", wrap(strings.Replace(existing, `"position":null`, `"position":null,"order":1`, 1), ""), ""},
		{"translation forbidden", wrap(strings.Replace(existing, `"position":null`, `"position":null,"translation":"unrelated"`, 1), ""), ""},
		{"unknown top field", `{"existing":[],"discovered":[],"extra":true}`, ""},
		{"trailing data", wrap(existing, "") + ` {}`, ""},
	} {
		t.Run(row.name, func(t *testing.T) {
			result, err := decodeRecognitionAnswer(row.answer, sources)
			if err == nil || len(result.Items) != 0 || strings.Contains(err.Error(), "private original") {
				t.Fatal("invalid response was accepted, partially returned, or leaked private text", result, err)
			}
			if row.strategy != "" {
				var validation *automation.ValidationError
				if !errors.As(err, &validation) || validation.Strategy != row.strategy {
					t.Fatal("correction lost the specific failing contract", err)
				}
			}
		})
	}
}

func TestRecognitionRequiresCompleteMissingPosition(t *testing.T) {
	sources := []automation.ProviderSource{{ID: 7, Order: 1, X: new(0.3)}}
	for _, position := range []string{`null`, `{}`, `{"x":0.3,"y":0.4}`, `{"x":0.3,"y":0.4,"position_type":"inside","order":1}`} {
		if result, err := decodeRecognitionAnswer(`{"existing":[{"source_id":"7","content":"text","position":`+position+`}],"discovered":[]}`, sources); err == nil || len(result.Items) != 0 {
			t.Fatal("incomplete legacy position accepted", position, result, err)
		}
	}
}

func TestRecognitionRejectsRepeatedAndAliasedFields(t *testing.T) {
	existing := `{"source_id":"7","content":"original","position":{"x":0.2,"y":0.3,"position_type":"inside"}}`
	discovery := `{"before_source_id":"","content":"new","x":0.4,"y":0.5,"position_type":"outside"}`
	valid := `{"existing":[` + existing + `],"discovered":[` + discovery + `]}`
	sources := []automation.ProviderSource{{ID: 7, Order: 1}}
	for _, row := range []struct{ name, answer string }{
		{"duplicate discoveries erase new entries", strings.TrimSuffix(valid, "}") + `,"discovered":[]}`},
		{"case collision erases new entries", strings.TrimSuffix(valid, "}") + `,"Discovered":[]}`},
		{"case alias without collision", strings.Replace(valid, `"discovered"`, `"Discovered"`, 1)},
		{"duplicate source identity", strings.Replace(valid, `"source_id":"7"`, `"source_id":"7","source_id":"7"`, 1)},
		{"case alias for source identity", strings.Replace(valid, `"source_id":"7"`, `"source_id":"7","Source_ID":"7"`, 1)},
		{"duplicate existing content", strings.Replace(valid, `"content":"original"`, `"content":"original","content":"replacement"`, 1)},
		{"duplicate discovery content", strings.Replace(valid, `"content":"new"`, `"content":"new","content":"replacement"`, 1)},
		{"case alias for discovery content", strings.Replace(valid, `"content":"new"`, `"content":"new","Content":"replacement"`, 1)},
		{"duplicate position object", strings.Replace(valid, `"position":`, `"position":null,"position":`, 1)},
		{"duplicate nested coordinate", strings.Replace(valid, `"x":0.2`, `"x":0.2,"x":0.8`, 1)},
		{"case alias for nested coordinate", strings.Replace(valid, `"x":0.2`, `"x":0.2,"X":0.8`, 1)},
		{"duplicate nested position type", strings.Replace(valid, `"position_type":"inside"`, `"position_type":"inside","position_type":"outside"`, 1)},
		{"escaped duplicate key", strings.Replace(valid, `"content":"new"`, `"content":"new","con\u0074ent":"replacement"`, 1)},
	} {
		t.Run(row.name, func(t *testing.T) {
			result, err := decodeRecognitionAnswer(row.answer, sources)
			var validation *automation.ValidationError
			if !errors.As(err, &validation) || validation.Strategy != "json_fields" || len(result.Items) != 0 {
				t.Fatal("repeated or aliased field silently replaced earlier data", result, err)
			}
		})
	}
	result, err := decodeRecognitionAnswer(valid, sources)
	if err != nil || len(result.Items) != 2 || *result.Items[0].Content != "original" || *result.Items[1].Content != "new" {
		t.Fatal("unique fields in different objects are no longer valid", result, err)
	}
}

func TestRecognitionCombinedCapacityAndEmptyPage(t *testing.T) {
	if result, err := decodeRecognitionAnswer(`{"existing":[],"discovered":[]}`, nil); err != nil || result.Items == nil || len(result.Items) != 0 {
		t.Fatal("text-free page cannot complete", result, err)
	}
	existing := []any{map[string]any{"source_id": "7", "content": "old", "position": nil}}
	discovered := make([]any, automation.MaxModelItems)
	for i := range discovered {
		discovered[i] = map[string]any{"before_source_id": "", "content": "new", "x": 0.2, "y": 0.3, "position_type": "inside"}
	}
	answer, err := json.Marshal(map[string]any{"existing": existing, "discovered": discovered})
	if err != nil {
		t.Fatal(err)
	}
	sources := []automation.ProviderSource{{ID: 7, Order: 1, X: new(0.2), Y: new(0.3), PositionType: new("inside")}}
	if result, err := decodeRecognitionAnswer(string(answer), sources); err == nil || len(result.Items) != 0 {
		t.Fatal("combined arrays exceeded the page capacity", result, err)
	}
}
