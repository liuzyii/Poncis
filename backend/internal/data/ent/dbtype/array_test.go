package dbtype

import (
	"slices"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
)

func TestStringArrayPreservesNullEmptyAndEscapedValues(t *testing.T) {
	for _, expected := range []StringArray{nil, {}, {"comma,value", "quote\"value", "日本語", ""}} {
		value, err := expected.Value()
		if err != nil {
			t.Fatal(err)
		}
		var actual StringArray
		if err := actual.Scan(value); err != nil || !slices.Equal(actual, expected) || (actual == nil) != (expected == nil) {
			t.Fatalf("text round trip: got %#v, want %#v, error %v", actual, expected, err)
		}
		binary, err := pgtype.NewMap().Encode(pgtype.TextArrayOID, pgtype.BinaryFormatCode, []string(expected), nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := actual.Scan(binary); err != nil || !slices.Equal(actual, expected) || (actual == nil) != (expected == nil) {
			t.Fatalf("binary round trip: got %#v, want %#v, error %v", actual, expected, err)
		}
	}
	var empty StringArray
	if err := empty.Scan([]string(nil)); err != nil || empty != nil {
		t.Fatalf("typed SQL NULL became an empty array: %#v, %v", empty, err)
	}
	if err := empty.Scan([]string{}); err != nil || empty == nil {
		t.Fatalf("empty typed array became SQL NULL: %#v, %v", empty, err)
	}
	input := []string{"original"}
	if err := empty.Scan(input); err != nil {
		t.Fatal(err)
	}
	input[0] = "changed"
	if empty[0] != "original" {
		t.Fatal("scanner retained the driver's mutable slice")
	}
}
