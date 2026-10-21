package tasks

import (
	"encoding/json"
	"math"
	"reflect"
	"testing"
)

func TestDurableIDContainersPreserveIntegerPrecision(t *testing.T) {
	ids := []jsonID{1, 9007199254740993, math.MaxInt64}
	raw, err := json.Marshal(ids)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != `["1","9007199254740993","9223372036854775807"]` {
		t.Fatalf("IDs must be decimal strings: %s", raw)
	}
	var back []jsonID
	if err := json.Unmarshal(raw, &back); err != nil || !reflect.DeepEqual(ids, back) {
		t.Fatalf("string receipt lost precision: %v, %v", back, err)
	}
	if err := json.Unmarshal([]byte(`[1,9007199254740993,9223372036854775807]`), &back); err != nil || !reflect.DeepEqual(ids, back) {
		t.Fatalf("earlier numeric receipt lost precision: %v, %v", back, err)
	}
	for _, raw := range []string{`1.5`, `"not-an-id"`, `9223372036854775808`, `null`} {
		var id jsonID
		if err := json.Unmarshal([]byte(raw), &id); err == nil {
			t.Fatalf("invalid stored ID accepted: %s", raw)
		}
	}
}
