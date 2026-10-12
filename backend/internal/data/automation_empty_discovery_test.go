package data

import (
	"encoding/json"
	"testing"

	"poncis/backend/internal/biz/editing"
	entmodel "poncis/backend/internal/data/ent"
)

func TestEmptyDiscoveryReceiptsRequireSuccessfulCompleteCurrentDiscovery(t *testing.T) {
	version := editing.FileVersion{ID: 21, SourceSetVersion: 3}
	input := json.RawMessage(`{"snapshot_version":2,"file_id":"11","file_version_id":"21","asset_id":"31","source_set_version":3,"source_language":"ja","target_language":"zh-CN","sources":[],"terms":[],"initial_page":true}`)
	snapshot := json.RawMessage(`{"snapshot_version":2,"source_language":"ja","asset_id":"31","sources":[],"initial_page":true}`)
	arguments := json.RawMessage(`{"file_version_id":"21","source_set_version":3,"mode":"both","overwrite":false}`)
	for _, row := range []struct {
		name    string
		status  string
		result  json.RawMessage
		version editing.FileVersion
		want    bool
	}{
		{"complete empty discovery", "succeeded", json.RawMessage(`{"items":[]}`), version, true},
		{"absent result", "succeeded", nil, version, false},
		{"null result", "succeeded", json.RawMessage(`null`), version, false},
		{"missing items", "succeeded", json.RawMessage(`{}`), version, false},
		{"null items", "succeeded", json.RawMessage(`{"items":null}`), version, false},
		{"malformed result", "succeeded", json.RawMessage(`{"items":`), version, false},
		{"nonempty discovery", "succeeded", json.RawMessage(`{"items":[{"item_key":"bubble","content":"原文"}]}`), version, false},
		{"failed result", "failed", json.RawMessage(`{"items":[]}`), version, false},
		{"running result", "running", json.RawMessage(`{"items":[]}`), version, false},
		{"cancelled result", "cancelled", json.RawMessage(`{"items":[]}`), version, false},
		{"superseded source set", "succeeded", json.RawMessage(`{"items":[]}`), editing.FileVersion{ID: 21, SourceSetVersion: 4}, false},
		{"different active version", "succeeded", json.RawMessage(`{"items":[]}`), editing.FileVersion{ID: 22, SourceSetVersion: 3}, false},
	} {
		t.Run(row.name, func(t *testing.T) {
			prefill := &entmodel.PrefillTask{FileVersionID: 21, Status: row.status, InputJSON: input, ResultJSON: row.result}
			analysis := &entmodel.AnalysisTask{FileVersionID: 21, Status: row.status, InputJSON: snapshot, Arguments: arguments, ResultJSON: row.result}
			if got := emptyPrefillDiscovery(prefill, row.version); got != row.want {
				t.Fatalf("prefill empty=%t, want %t", got, row.want)
			}
			if got := emptyAnalysisDiscovery(analysis, row.version); got != row.want {
				t.Fatalf("analysis empty=%t, want %t", got, row.want)
			}
		})
	}
	for _, raw := range []json.RawMessage{
		json.RawMessage(`{"snapshot_version":2,"file_version_id":"21","source_set_version":3,"initial_page":false}`),
		json.RawMessage(`{"snapshot_version":2,"file_version_id":"22","source_set_version":3,"initial_page":true}`),
		json.RawMessage(`{"snapshot_version":1,"file_version_id":"21","source_set_version":3,"initial_page":true}`),
		json.RawMessage(`{"snapshot_version":2,"file_version_id":"21","source_set_version":`),
	} {
		if emptyPrefillDiscovery(&entmodel.PrefillTask{FileVersionID: 21, Status: "succeeded", InputJSON: raw, ResultJSON: json.RawMessage(`{"items":[]}`)}, version) {
			t.Fatal("non-initial, inconsistent or unusable prefill snapshot skipped discovery", string(raw))
		}
	}
	for _, raw := range []json.RawMessage{
		json.RawMessage(`{"snapshot_version":2,"initial_page":false}`),
		json.RawMessage(`{"snapshot_version":1,"initial_page":true}`),
		json.RawMessage(`{"snapshot_version":2,"initial_page":`),
	} {
		if emptyAnalysisDiscovery(&entmodel.AnalysisTask{FileVersionID: 21, Status: "succeeded", InputJSON: raw, Arguments: arguments, ResultJSON: json.RawMessage(`{"items":[]}`)}, version) {
			t.Fatal("non-initial or unusable analysis snapshot skipped discovery", string(raw))
		}
	}
	for _, raw := range []json.RawMessage{
		json.RawMessage(`{"file_version_id":"22","source_set_version":3}`),
		json.RawMessage(`{"file_version_id":"21","source_set_version":4}`),
		json.RawMessage(`{"file_version_id":"21","source_set_version":`),
	} {
		if emptyAnalysisDiscovery(&entmodel.AnalysisTask{FileVersionID: 21, Status: "succeeded", InputJSON: snapshot, Arguments: raw, ResultJSON: json.RawMessage(`{"items":[]}`)}, version) {
			t.Fatal("inconsistent or unusable analysis arguments skipped discovery", string(raw))
		}
	}
}
