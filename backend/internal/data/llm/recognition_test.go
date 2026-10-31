package llm

import (
	"errors"
	"strings"
	"testing"

	"poncis/backend/internal/biz/automation"
)

func TestRecognitionPreservesReadingOrderAndCompletePositions(t *testing.T) {
	answer := `{"items":[{"content":"first","x":0.123456,"y":0.3,"position_type":"inside"},{"content":"second","x":0.7,"y":0.9,"position_type":"outside"}]}`
	result, err := decodeRecognitionAnswer(answer)
	if err != nil || len(result.Items) != 2 || result.Items[0].Content != "first" || result.Items[1].Content != "second" || *result.Items[0].X != 0.123456 || *result.Items[1].PositionType != "outside" {
		t.Fatal("recognition changed text, positions or reading order", result, err)
	}
	result, err = decodeRecognitionAnswer(`{"items":[]}`)
	if err != nil || result.Items == nil || len(result.Items) != 0 {
		t.Fatal("text-free page cannot complete", result, err)
	}
}

func TestRecognitionRejectsInvalidProtocolWithoutPartialResult(t *testing.T) {
	item := `{"content":"private original","x":0.4,"y":0.5,"position_type":"outside"}`
	wrap := func(value string) string { return `{"items":[` + item + `,` + value + `]}` }
	for _, row := range []struct {
		name, answer string
		want         automation.ModelOutputError
	}{
		{"code fence", "```json\n{\"items\":[]}\n```", automation.ModelOutputCodeFence},
		{"invalid JSON", `{"items":[`, automation.ModelOutputJSONSyntax},
		{"missing fields", `{}`, automation.ModelOutputMissingItems},
		{"null items", `{"items":null}`, automation.ModelOutputMissingItems},
		{"null item", wrap(`null`), automation.ModelOutputMissingItemFields},
		{"missing content", wrap(`{"x":0.4,"y":0.5,"position_type":"outside"}`), automation.ModelOutputMissingItemFields},
		{"null content", wrap(strings.Replace(item, `"private original"`, `null`, 1)), automation.ModelOutputMissingItemFields},
		{"nonstring content", wrap(strings.Replace(item, `"private original"`, `5`, 1)), automation.ModelOutputJSONType},
		{"missing x", wrap(strings.Replace(item, `"x":0.4,`, ``, 1)), automation.ModelOutputMissingItemFields},
		{"null y", wrap(strings.Replace(item, `"y":0.5`, `"y":null`, 1)), automation.ModelOutputMissingItemFields},
		{"wrong coordinate type", wrap(strings.Replace(item, `"x":0.4`, `"x":"0.4"`, 1)), automation.ModelOutputJSONType},
		{"missing position type", wrap(strings.Replace(item, `,"position_type":"outside"`, ``, 1)), automation.ModelOutputMissingItemFields},
		{"model numbering forbidden", wrap(strings.Replace(item, `"content":`, `"order":1,"content":`, 1)), automation.ModelOutputUnknownField},
		{"database identity forbidden", wrap(strings.Replace(item, `"content":`, `"source_id":"7","content":`, 1)), automation.ModelOutputUnknownField},
		{"insertion target forbidden", wrap(strings.Replace(item, `"content":`, `"before":"end","content":`, 1)), automation.ModelOutputUnknownField},
		{"translation forbidden", wrap(strings.Replace(item, `"content":`, `"translation":"other","content":`, 1)), automation.ModelOutputUnknownField},
		{"old slot protocol", `{"originals":{},"discovered":[]}`, automation.ModelOutputUnknownField},
		{"unknown top field", `{"items":[],"extra":true}`, automation.ModelOutputUnknownField},
		{"trailing data", `{"items":[]} {}`, automation.ModelOutputTrailingData},
	} {
		t.Run(row.name, func(t *testing.T) {
			result, err := decodeRecognitionAnswer(row.answer)
			if !errors.Is(err, automation.ErrInvalidModelOutput) || !errors.Is(err, row.want) || len(result.Items) != 0 || strings.Contains(err.Error(), "private original") {
				t.Fatal("invalid response accepted, partially returned or leaked private text", result, err)
			}
		})
	}
}

func TestRecognitionRejectsRepeatedAndAliasedFields(t *testing.T) {
	valid := `{"items":[{"content":"original","x":0.2,"y":0.3,"position_type":"inside"}]}`
	for _, row := range []struct{ name, answer string }{
		{"duplicate items erase entries", strings.TrimSuffix(valid, "}") + `,"items":[]}`},
		{"case collision erases entries", strings.TrimSuffix(valid, "}") + `,"Items":[]}`},
		{"case alias without collision", strings.Replace(valid, `"items"`, `"Items"`, 1)},
		{"duplicate content", strings.Replace(valid, `"content":"original"`, `"content":"original","content":"replacement"`, 1)},
		{"case alias for content", strings.Replace(valid, `"content":"original"`, `"content":"original","Content":"replacement"`, 1)},
		{"duplicate coordinate", strings.Replace(valid, `"x":0.2`, `"x":0.2,"x":0.8`, 1)},
		{"case alias for coordinate", strings.Replace(valid, `"x":0.2`, `"x":0.2,"X":0.8`, 1)},
		{"duplicate position type", strings.Replace(valid, `"position_type":"inside"`, `"position_type":"inside","position_type":"outside"`, 1)},
		{"escaped duplicate key", strings.Replace(valid, `"content":"original"`, `"content":"original","con\u0074ent":"replacement"`, 1)},
	} {
		t.Run(row.name, func(t *testing.T) {
			result, err := decodeRecognitionAnswer(row.answer)
			if !errors.Is(err, automation.ErrInvalidModelOutput) || len(result.Items) != 0 {
				t.Fatal("repeated or aliased field silently replaced earlier data", result, err)
			}
		})
	}
}
