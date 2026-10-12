package api

import (
	"encoding/json"
	"testing"

	"poncis/backend/internal/biz/editing"
)

func TestHistoryDTOUsesEditorNameSnapshot(t *testing.T) {
	version := int64(7)
	for _, test := range []struct {
		name         string
		value        any
		versionField string
	}{
		{"source", sourceRevisionDTO(editing.SourceRevision{
			ID: 1<<54 + 1, SourceID: 1<<54 + 2, EditorName: "编辑时的名字", SourceVersion: &version,
		}), "source_version"},
		{"translation", translationRevisionDTO(editing.TranslationRevision{
			ID: 1<<54 + 1, TranslationID: 1<<54 + 2, EditorName: "编辑时的名字", TranslationVersion: &version,
		}), "translation_version"},
	} {
		t.Run(test.name, func(t *testing.T) {
			encoded, err := json.Marshal(test.value)
			if err != nil {
				t.Fatal(err)
			}
			var fields map[string]any
			if err := json.Unmarshal(encoded, &fields); err != nil {
				t.Fatal(err)
			}
			if fields["editor_name"] != "编辑时的名字" || fields["id"] != "18014398509481985" {
				t.Fatalf("editor snapshot or decimal ID lost: %s", encoded)
			}
			if _, exists := fields["edited_by"]; exists {
				t.Fatalf("history still exposes a user ID: %s", encoded)
			}
			if fields[test.versionField] != float64(version) {
				t.Fatalf("internal revision identity lost: %s", encoded)
			}
		})
	}
}
