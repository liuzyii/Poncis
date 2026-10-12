package data

import (
	"encoding/json"
	"math"
	"reflect"
	"testing"

	entmodel "poncis/backend/internal/data/ent"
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

func TestAppliedItemReceiptsReadDecimalStringsAndEarlierNumbers(t *testing.T) {
	for _, raw := range []string{`{"item":"9007199254740993"}`, `{"item":9007199254740993}`} {
		value, err := taskValue(&entmodel.PrefillTask{AppliedItems: json.RawMessage(raw)})
		if err != nil || value.Applied["item"] != 9007199254740993 {
			t.Fatalf("applied item identity lost: %+v, %v", value.Applied, err)
		}
	}
}
