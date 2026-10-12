package data

import (
	"context"
	"encoding/json"

	"poncis/backend/internal/biz/automation"
	"poncis/backend/internal/biz/editing"
	entmodel "poncis/backend/internal/data/ent"
	"poncis/backend/internal/data/ent/analysistask"
	"poncis/backend/internal/data/ent/prefilltask"
	"poncis/backend/internal/data/postgres"
)

// emptyDiscoveryVersions accepts only active image versions with no live sources, supplied by its
// caller. A completed initial discovery is reusable only while its captured source set still matches.
func emptyDiscoveryVersions(ctx context.Context, db postgres.DBTX, versions []editing.FileVersion) (map[int64]bool, error) {
	confirmed := make(map[int64]bool)
	if len(versions) == 0 {
		return confirmed, nil
	}
	current := make(map[int64]editing.FileVersion, len(versions))
	ids := make([]int64, 0, len(versions))
	for _, version := range versions {
		current[version.ID] = version
		ids = append(ids, version.ID)
	}
	client := postgres.ORM(db)
	tasks, err := client.PrefillTask.Query().
		Where(prefilltask.FileVersionIDIn(ids...), prefilltask.StatusEQ("succeeded"), prefilltask.ResultJSONNotNil()).
		Select(prefilltask.FieldFileVersionID, prefilltask.FieldStatus, prefilltask.FieldInputJSON, prefilltask.FieldResultJSON).
		All(ctx)
	if err != nil {
		return nil, err
	}
	for _, task := range tasks {
		if emptyPrefillDiscovery(task, current[task.FileVersionID]) {
			confirmed[task.FileVersionID] = true
		}
	}
	analyses, err := client.AnalysisTask.Query().
		Where(analysistask.FileVersionIDIn(ids...), analysistask.StatusEQ("succeeded"), analysistask.ResultJSONNotNil()).
		Select(analysistask.FieldFileVersionID, analysistask.FieldStatus, analysistask.FieldArguments, analysistask.FieldInputJSON, analysistask.FieldResultJSON).
		All(ctx)
	if err != nil {
		return nil, err
	}
	for _, analysis := range analyses {
		if emptyAnalysisDiscovery(analysis, current[analysis.FileVersionID]) {
			confirmed[analysis.FileVersionID] = true
		}
	}
	return confirmed, nil
}

func emptyPrefillDiscovery(task *entmodel.PrefillTask, version editing.FileVersion) bool {
	if task.Status != "succeeded" || task.FileVersionID != version.ID || !emptyDiscoveryResult(task.ResultJSON) {
		return false
	}
	input, err := decodePrefillInput(task.InputJSON)
	return err == nil && input.InitialPage && input.FileVersionID == version.ID && input.SourceSetVersion == version.SourceSetVersion
}

func emptyAnalysisDiscovery(task *entmodel.AnalysisTask, version editing.FileVersion) bool {
	if task.Status != "succeeded" || task.FileVersionID != version.ID || !emptyDiscoveryResult(task.ResultJSON) {
		return false
	}
	var args automation.AnalyzeArguments
	if err := json.Unmarshal(task.Arguments, &args); err != nil {
		return false
	}
	snapshot, err := decodeAnalysisSnapshot(task.InputJSON)
	return err == nil && snapshot.InitialPage && args.FileVersionID == version.ID && args.SourceSetVersion == version.SourceSetVersion
}

func emptyDiscoveryResult(raw json.RawMessage) bool {
	var result automation.ModelResult
	return json.Unmarshal(raw, &result) == nil && result.Items != nil && len(result.Items) == 0
}
