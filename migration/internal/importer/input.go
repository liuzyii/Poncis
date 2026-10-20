// Package importer imports an offline moeflow snapshot without starting jobs or notifications.
package importer

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

//go:embed legacy-field-mapping.csv
var mappingFiles embed.FS

const MappingVersion = "v0.32"

type Document map[string]any
type Dataset map[string][]Document
type Manifest struct {
	SourceInstance        string              `json:"source_instance"`
	SourceVersion         string              `json:"source_version"`
	SnapshotID            string              `json:"snapshot_id"`
	WritesStopped         bool                `json:"writes_stopped"`
	Collections           map[string]string   `json:"collections"`
	LanguageCodes         map[string]string   `json:"language_codes"`
	PermissionMap         map[string][]string `json:"permission_map"`
	FileGroups            map[string]string   `json:"file_groups"`
	ActiveVersions        map[string]string   `json:"active_versions"`
	FilePrefix            string              `json:"file_prefix"`
	OutputPrefix          string              `json:"output_prefix"`
	DefaultSourceLanguage string              `json:"default_source_language,omitempty"`
	DefaultTargetLanguage string              `json:"default_target_language,omitempty"`
}
type Issue struct {
	Severity string `json:"severity"`
	Model    string `json:"model"`
	ID       string `json:"id"`
	Field    string `json:"field"`
	Message  string `json:"message"`
}
type Report struct {
	SourceInstance string            `json:"source_instance"`
	SourceVersion  string            `json:"source_version"`
	SnapshotID     string            `json:"snapshot_id"`
	MappingVersion string            `json:"mapping_version"`
	SourceCounts   map[string]int    `json:"source_counts"`
	ImportedCounts map[string]int    `json:"imported_counts"`
	Issues         []Issue           `json:"issues"`
	IDMap          map[string]string `json:"id_map"`
	Applied        bool              `json:"applied"`
}

func aliases() (map[string]map[string]string, error) {
	raw, e := mappingFiles.ReadFile("legacy-field-mapping.csv")
	if e != nil {
		return nil, e
	}
	reader := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(raw, []byte{0xef, 0xbb, 0xbf})))
	records, e := reader.ReadAll()
	if e != nil {
		return nil, e
	}
	out := map[string]map[string]string{}
	for _, r := range records[1:] {
		if out[r[0]] == nil {
			out[r[0]] = map[string]string{}
		}
		out[r[0]][r[1]] = r[2]
	}
	return out, nil
}
func Load(directory, manifestPath string) (Dataset, Manifest, error) {
	var manifest Manifest
	raw, e := os.ReadFile(manifestPath)
	if e != nil {
		return nil, manifest, e
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if e = d.Decode(&manifest); e != nil {
		return nil, manifest, e
	}
	if manifest.SourceInstance == "" || manifest.SourceVersion == "" || manifest.SnapshotID == "" || !manifest.WritesStopped {
		return nil, manifest, fmt.Errorf("manifest must identify source/version/snapshot and assert stopped writers")
	}
	var trailing any
	if d.Decode(&trailing) != io.EOF {
		return nil, manifest, fmt.Errorf("manifest has trailing data")
	}
	var supplied map[string]any
	if e = json.Unmarshal(raw, &supplied); e != nil {
		return nil, manifest, e
	}
	for _, key := range []string{"file_prefix", "output_prefix"} {
		if _, ok := supplied[key]; !ok {
			return nil, manifest, fmt.Errorf("manifest must specify actual legacy %s (empty is allowed)", key)
		}
	}
	a, e := aliases()
	if e != nil {
		return nil, manifest, e
	}
	out := Dataset{}
	for model := range a {
		name := manifest.Collections[model]
		if name == "" {
			name = model + ".json"
		}
		if filepath.Base(name) != name {
			return nil, manifest, fmt.Errorf("collection file must be a basename")
		}
		raw, e = os.ReadFile(filepath.Join(directory, name))
		if os.IsNotExist(e) {
			return nil, manifest, fmt.Errorf("snapshot collection %s is missing; export an empty array for empty collections", model)
		}
		if e != nil {
			return nil, manifest, e
		}
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		documents := []Document{}
		if len(bytes.TrimSpace(raw)) == 0 {
			return nil, manifest, fmt.Errorf("snapshot collection %s is empty; export an empty array for empty collections", model)
		}
		if bytes.TrimSpace(raw)[0] == '[' {
			if e = dec.Decode(&documents); e != nil {
				return nil, manifest, fmt.Errorf("%s: %w", model, e)
			}
			var trailing any
			if dec.Decode(&trailing) != io.EOF {
				return nil, manifest, fmt.Errorf("snapshot collection %s has trailing data", model)
			}
		} else {
			for {
				var doc Document
				e = dec.Decode(&doc)
				if e == io.EOF {
					break
				}
				if e != nil {
					return nil, manifest, fmt.Errorf("%s: %w", model, e)
				}
				documents = append(documents, doc)
			}
		}
		seen := map[string]bool{}
		for _, doc := range documents {
			id := text(doc["_id"])
			if id == "" || seen[id] {
				return nil, manifest, fmt.Errorf("%s has missing or duplicate _id", model)
			}
			seen[id] = true
			for field, alias := range a[model] {
				if value, ok := doc[alias]; ok {
					if existing, also := doc[field]; also && field != alias && !reflectJSONEqual(existing, value) {
						return nil, manifest, fmt.Errorf("%s/%s alias conflicts with field %s", model, id, field)
					}
					doc[field] = value
				}
			}
		}
		out[model] = documents
	}
	return out, manifest, nil
}
func reflectJSONEqual(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return bytes.Equal(x, y)
}
func text(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case map[string]any:
		for _, key := range []string{"$oid", "$id", "$ref"} {
			if v, ok := x[key]; ok {
				return text(v)
			}
		}
	}
	return ""
}
func number(v any) int64 {
	switch x := v.(type) {
	case json.Number:
		i, _ := x.Int64()
		return i
	case float64:
		return int64(x)
	case map[string]any:
		for _, key := range []string{"$numberInt", "$numberLong"} {
			if v, ok := x[key]; ok {
				i, _ := strconv.ParseInt(text(v), 10, 64)
				return i
			}
		}
	}
	return 0
}
func boolean(v any) bool { b, _ := v.(bool); return b }
func floating(v any) *float64 {
	var n float64
	var e error
	switch x := v.(type) {
	case json.Number:
		n, e = x.Float64()
	case float64:
		n = x
	default:
		return nil
	}
	if e != nil || !(n >= 0 && n <= 1) {
		return nil
	}
	n = math.Round(n*10000) / 10000
	return &n
}

// timestamp maps a known legacy instant to Unix milliseconds. A nil remains
// unknown; zero is the valid epoch and must never be treated as missing.
func timestamp(v any) any {
	if m, ok := v.(map[string]any); ok {
		if raw, ok := m["$date"]; ok {
			if m, ok := raw.(map[string]any); ok {
				if millis, ok := m["$numberLong"]; ok {
					n, err := strconv.ParseInt(text(millis), 10, 64)
					if err == nil {
						return n
					}
					return nil
				}
			}
			if n, ok := raw.(json.Number); ok {
				value, err := n.Int64()
				if err == nil {
					return value
				}
				return nil
			}
			return timestamp(raw)
		}
	}
	if value, ok := v.(string); ok {
		instant, err := time.Parse(time.RFC3339Nano, value)
		if err == nil {
			return instant.UnixMilli()
		}
	}
	return nil
}
func hashDoc(d Document) string {
	raw, _ := json.Marshal(d)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}
func values(v any) []any {
	if a, ok := v.([]any); ok {
		return a
	}
	return nil
}
func validEmail(s string) bool { return strings.Contains(s, "@") && len(s) < 255 }
