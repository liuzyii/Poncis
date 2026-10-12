package data

import (
	"encoding/json"
	"reflect"
	"testing"

	"poncis/backend/internal/biz/automation"
	"poncis/backend/internal/biz/editing"
)

func TestDurableAutomationSnapshots(t *testing.T) {
	// An independently written fixture verifies the current persisted contract.
	raw := []byte(`{"file_id":"2170419830","file_version_id":"3080064536","asset_id":"3008443898","source_set_version":12,"source_language":"ja","target_language":"zh-CN","initial_page":false,"sources":[{"source":{"id":"400234023","project_id":"703916114","file_version_id":"3080064536","order_key":9,"content":"東京","x":0.4,"y":0.7,"position_type":"inside","line_break_after":false,"requirement":"required","archived":false,"text_version":4,"version":6},"replace":{"translation_id":"3185987134","expected_version":8},"current":{"id":"3185987134","version":8,"content":"东京","selected":true}}],"terms":[{"id":"2731417303","source":"東京","target":"东京","tip":"地名","version":3}],"context":{"version":1,"project":{"name":"作品"},"current_page":{"file_id":"2170419830","file_version_id":"3080064536"}},"snapshot_version":2}`)
	in, err := decodePrefillInput(raw)
	if err != nil {
		t.Fatal(err)
	}
	if in.FileVersionID != 3080064536 || in.SourceSetVersion != 12 || in.Sources[0].Source.TextVersion != 4 || in.Sources[0].Current == nil || in.Sources[0].Current.Version != 8 || !in.Sources[0].Current.Selected || in.Sources[0].Source.LineBreakAfter == nil || *in.Sources[0].Source.LineBreakAfter || in.Context.Project.Name != "作品" {
		t.Fatal("persisted identity, edit protection or context was lost")
	}
	encoded, err := encodePrefillInput(in)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]json.RawMessage
	if err = json.Unmarshal(encoded, &doc); err != nil || string(doc["snapshot_version"]) != "2" || string(doc["file_version_id"]) != `"3080064536"` {
		t.Fatal("new snapshot contract is not explicit", err)
	}
	back, err := decodePrefillInput(encoded)
	if err != nil || !reflect.DeepEqual(in, back) {
		t.Fatal("prefill snapshot lost protected fields", err)
	}
	analysis := automation.AnalysisSnapshot{SourceLanguage: in.SourceLanguage, AssetID: in.AssetID, Sources: []editing.Source{in.Sources[0].Source}}
	encoded, err = encodeAnalysisSnapshot(analysis)
	if err != nil {
		t.Fatal(err)
	}
	analysisBack, err := decodeAnalysisSnapshot(encoded)
	if err != nil || !reflect.DeepEqual(analysis, analysisBack) {
		t.Fatal("analysis snapshot lost protected fields", err)
	}
	for _, raw := range [][]byte{[]byte(`{"snapshot_version":0}`), []byte(`{"snapshot_version":1}`), []byte(`{"snapshot_version":3}`)} {
		if _, err := decodeAnalysisSnapshot(raw); err == nil {
			t.Fatal("unsupported snapshot accepted")
		}
		if _, err := decodePrefillInput(raw); err == nil {
			t.Fatal("unsupported snapshot accepted")
		}
	}
}
