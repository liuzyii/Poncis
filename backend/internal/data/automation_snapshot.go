package data

import (
	"encoding/json"
	"fmt"

	"poncis/backend/internal/biz/automation"
	"poncis/backend/internal/biz/editing"
)

// Durable snapshots have their own storage contract. Domain structs can change without
// silently losing fields in queued work, and never carry database serialization tags.
type storedSource struct {
	ID             int64    `json:"id,string"`
	ProjectID      int64    `json:"project_id,string"`
	FileVersionID  int64    `json:"file_version_id,string"`
	OrderKey       int64    `json:"order_key"`
	Content        string   `json:"content"`
	X              *float64 `json:"x,omitempty"`
	Y              *float64 `json:"y,omitempty"`
	PositionType   *string  `json:"position_type,omitempty"`
	LineBreakAfter *bool    `json:"line_break_after,omitempty"`
	Requirement    string   `json:"requirement"`
	Archived       bool     `json:"archived"`
	TextVersion    int64    `json:"text_version"`
	Version        int64    `json:"version"`
}

func sourceSnapshot(value editing.Source) storedSource {
	return storedSource{value.ID, value.ProjectID, value.FileVersionID, value.OrderKey,
		value.Content, value.X, value.Y, value.PositionType, value.LineBreakAfter,
		value.Requirement, value.Archived, value.TextVersion, value.Version}
}

func (value storedSource) source() editing.Source {
	return editing.Source{ID: value.ID, ProjectID: value.ProjectID, FileVersionID: value.FileVersionID,
		OrderKey: value.OrderKey, Content: value.Content, X: value.X, Y: value.Y,
		PositionType: value.PositionType, LineBreakAfter: value.LineBreakAfter,
		Requirement: value.Requirement, Archived: value.Archived,
		TextVersion: value.TextVersion, Version: value.Version}
}

type storedCurrentText struct {
	ID       int64  `json:"id,string"`
	Version  int64  `json:"version"`
	Content  string `json:"content"`
	Selected bool   `json:"selected"`
}

func currentSnapshot(value *automation.CurrentText) *storedCurrentText {
	if value == nil {
		return nil
	}
	return &storedCurrentText{value.ID, value.Version, value.Content, value.Selected}
}

func (value *storedCurrentText) current() *automation.CurrentText {
	if value == nil {
		return nil
	}
	return &automation.CurrentText{ID: value.ID, Version: value.Version, Content: value.Content, Selected: value.Selected}
}

type storedSourceInput struct {
	Source  storedSource            `json:"source"`
	Current *storedCurrentText      `json:"current,omitempty"`
	Replace *automation.Replacement `json:"replace,omitempty"`
}

type storedPrefillInput struct {
	SnapshotVersion  int                            `json:"snapshot_version"`
	FileID           int64                          `json:"file_id,string"`
	FileVersionID    int64                          `json:"file_version_id,string"`
	AssetID          int64                          `json:"asset_id,string"`
	SourceSetVersion int64                          `json:"source_set_version"`
	SourceLanguage   string                         `json:"source_language"`
	TargetLanguage   string                         `json:"target_language"`
	Sources          []storedSourceInput            `json:"sources"`
	Terms            []automation.TermReference     `json:"terms"`
	InitialPage      bool                           `json:"initial_page"`
	Context          *automation.TranslationContext `json:"context,omitempty"`
}

func encodePrefillInput(value automation.Input) ([]byte, error) {
	stored := storedPrefillInput{SnapshotVersion: 2, FileID: value.FileID, FileVersionID: value.FileVersionID,
		AssetID: value.AssetID, SourceSetVersion: value.SourceSetVersion, SourceLanguage: value.SourceLanguage,
		TargetLanguage: value.TargetLanguage, Terms: value.Terms, InitialPage: value.InitialPage, Context: value.Context,
		Sources: make([]storedSourceInput, 0, len(value.Sources))}
	for _, input := range value.Sources {
		stored.Sources = append(stored.Sources, storedSourceInput{Source: sourceSnapshot(input.Source),
			Current: currentSnapshot(input.Current), Replace: input.Replace})
	}
	return json.Marshal(stored)
}

func decodePrefillInput(raw []byte) (automation.Input, error) {
	var stored storedPrefillInput
	if err := json.Unmarshal(raw, &stored); err != nil {
		return automation.Input{}, err
	}
	if stored.SnapshotVersion != 2 {
		return automation.Input{}, fmt.Errorf("unsupported prefill snapshot version %d", stored.SnapshotVersion)
	}
	value := automation.Input{FileID: stored.FileID, FileVersionID: stored.FileVersionID, AssetID: stored.AssetID,
		SourceSetVersion: stored.SourceSetVersion, SourceLanguage: stored.SourceLanguage, TargetLanguage: stored.TargetLanguage,
		Terms: stored.Terms, InitialPage: stored.InitialPage, Context: stored.Context,
		Sources: make([]automation.SourceInput, 0, len(stored.Sources))}
	for _, input := range stored.Sources {
		value.Sources = append(value.Sources, automation.SourceInput{Source: input.Source.source(),
			Current: input.Current.current(), Replace: input.Replace})
	}
	return value, nil
}

type storedAnalysisSnapshot struct {
	SnapshotVersion int            `json:"snapshot_version"`
	SourceLanguage  string         `json:"source_language"`
	AssetID         int64          `json:"asset_id,string"`
	Sources         []storedSource `json:"sources"`
	InitialPage     bool           `json:"initial_page"`
}

func encodeAnalysisSnapshot(value automation.AnalysisSnapshot) ([]byte, error) {
	stored := storedAnalysisSnapshot{SnapshotVersion: 2, SourceLanguage: value.SourceLanguage,
		AssetID: value.AssetID, InitialPage: value.InitialPage, Sources: make([]storedSource, 0, len(value.Sources))}
	for _, source := range value.Sources {
		stored.Sources = append(stored.Sources, sourceSnapshot(source))
	}
	return json.Marshal(stored)
}

func decodeAnalysisSnapshot(raw []byte) (automation.AnalysisSnapshot, error) {
	var stored storedAnalysisSnapshot
	if err := json.Unmarshal(raw, &stored); err != nil {
		return automation.AnalysisSnapshot{}, err
	}
	if stored.SnapshotVersion != 2 {
		return automation.AnalysisSnapshot{}, fmt.Errorf("unsupported analysis snapshot version %d", stored.SnapshotVersion)
	}
	value := automation.AnalysisSnapshot{SourceLanguage: stored.SourceLanguage, AssetID: stored.AssetID,
		InitialPage: stored.InitialPage, Sources: make([]editing.Source, 0, len(stored.Sources))}
	for _, source := range stored.Sources {
		value.Sources = append(value.Sources, source.source())
	}
	return value, nil
}
