package api

import (
	"encoding/json"
	"testing"
	"time"

	"poncis/backend/internal/biz/editing"
)

// A saved record publishes its own identity, the derived project and this operation's byline; the
// retired revision fields must not return.
func TestSavedRecordDTOsKeepDecimalIDsAndByline(t *testing.T) {
	author := int64(1<<54 + 3)
	created := time.Date(2026, 10, 19, 0, 0, 0, 0, time.UTC)
	for _, row := range []struct {
		name    string
		value   any
		removed []string
	}{
		{"translation", translationDTO(editing.Translation{
			ID: 1<<54 + 1, ProjectID: 1<<54 + 2, SourceID: 1<<54 + 4, Content: "正文",
			CreatedBy: &author, CreatorName: "编辑时的名字", CreatedAt: &created,
		}), []string{"contributor_id", "updated_by", "updated_at", "translation_id", "editor_name", "occurred_at", "recorded_at", "history_id"}},
		{"proof", proofDTO(editing.Proof{
			ID: 1<<54 + 1, ProjectID: 1<<54 + 2, SourceID: 1<<54 + 4, Content: "校对",
			CreatedBy: &author, CreatorName: "编辑时的名字", CreatedAt: &created,
		}), []string{"contributor_id", "updated_by", "updated_at", "proof_id", "editor_name", "occurred_at", "recorded_at", "history_id"}},
	} {
		t.Run(row.name, func(t *testing.T) {
			encoded, err := json.Marshal(row.value)
			if err != nil {
				t.Fatal(err)
			}
			var fields map[string]any
			if err := json.Unmarshal(encoded, &fields); err != nil {
				t.Fatal(err)
			}
			if fields["id"] != "18014398509481985" || fields["project_id"] != "18014398509481986" || fields["source_id"] != "18014398509481988" {
				t.Fatalf("decimal IDs lost: %s", encoded)
			}
			if fields["created_by"] != "18014398509481987" || fields["creator_name"] != "编辑时的名字" || fields["created_at"] != "2026-10-19T00:00:00Z" {
				t.Fatalf("byline or time lost: %s", encoded)
			}
			for _, removed := range row.removed {
				if _, exists := fields[removed]; exists {
					t.Fatalf("saved record still exposes a removed field %s: %s", removed, encoded)
				}
			}
		})
	}
}
