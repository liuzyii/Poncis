package automation

import (
	"sort"
	"strconv"
	"strings"

	"poncis/backend/internal/biz/editing"
	"poncis/backend/internal/biz/terminology"
)

func editingSourcesInReadingOrder(sources []editing.Source) []editing.Source {
	out := append([]editing.Source(nil), sources...)
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].Order < out[j].Order
	})
	return out
}

func providerSourcesInReadingOrder(sources []ProviderSource) []ProviderSource {
	out := append([]ProviderSource(nil), sources...)
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].Order < out[j].Order
	})
	return out
}

// repairAnalysisResult only restores facts determined by the captured page.
// Recognition text and discoveries must be complete before any repair; saved
// text cannot substitute for recognition and no returned discovery is discarded.
func repairAnalysisResult(sources []editing.Source, raw ModelResult) (ModelResult, error) {
	sources = editingSourcesInReadingOrder(sources)
	if err := (ValidationRules[[]Item]{ResultLimit[Item](MaxModelItems),
		sourceReferences{sources: providerSources(sources), allowNew: true, requireAll: true}, originalText{},
	}).Validate(raw.Items); err != nil {
		return ModelResult{}, err
	}
	bySource := make(map[int64]Item, len(sources))
	items := append([]Item(nil), raw.Items...)
	hasNew := false
	for index, item := range items {
		if item.SourceID == nil {
			hasNew = true
			items[index].ItemKey = "new:" + strconv.Itoa(index)
			continue
		}
		bySource[*item.SourceID] = item
	}
	if hasNew {
		// Model ranks locate discoveries between saved anchors. Conflicting or
		// missing ranks cannot be repaired without guessing their reading order.
		seenOrders := make(map[int64]bool, len(items))
		for _, item := range items {
			if item.Order == nil || *item.Order <= 0 || seenOrders[*item.Order] {
				return ModelResult{}, invalidItem("reading_order", item, "Discoveries require a positive unique order for every entry")
			}
			seenOrders[*item.Order] = true
		}
		var previous int64
		for _, source := range sources {
			item := bySource[source.ID]
			if *item.Order <= previous {
				return ModelResult{}, invalidItem("reading_order", item, "Saved anchors are reordered; discovery placement is ambiguous. Keep saved relative order and place discoveries between those anchors")
			}
			previous = *item.Order
		}
		sort.SliceStable(items, func(i, j int) bool { return *items[i].Order < *items[j].Order })
	} else {
		// Without discoveries, the captured chain fully determines order.
		for index, source := range sources {
			items[index] = bySource[source.ID]
		}
	}
	known := make(map[int64]editing.Source, len(sources))
	for _, source := range sources {
		known[source.ID] = source
	}
	for index := range items {
		item := &items[index]
		item.Order = new(int64(index + 1))
		if item.SourceID != nil {
			source := known[*item.SourceID]
			item.ItemKey = "existing:" + strconv.FormatInt(source.ID, 10)
			if source.X != nil {
				item.X = source.X
			}
			if source.Y != nil {
				item.Y = source.Y
			}
			if source.PositionType != nil {
				item.PositionType = source.PositionType
			}
		}
	}
	return ModelResult{Items: items}, nil
}

type analysisRepairStats struct {
	Reordered     int
	PositionFixed int
}

func (s analysisRepairStats) Any() bool {
	return s.Reordered+s.PositionFixed > 0
}

func describeAnalysisRepairs(sources []editing.Source, raw, repaired ModelResult) analysisRepairStats {
	known := make(map[int64]editing.Source, len(sources))
	for _, source := range sources {
		known[source.ID] = source
	}
	var stats analysisRepairStats
	for index, item := range raw.Items {
		if item.Order == nil || *item.Order != int64(index+1) ||
			(item.SourceID == nil) != (repaired.Items[index].SourceID == nil) ||
			(item.SourceID != nil && repaired.Items[index].SourceID != nil && *item.SourceID != *repaired.Items[index].SourceID) {
			stats.Reordered++
		}
		if item.SourceID == nil {
			continue
		}
		source := known[*item.SourceID]
		if (source.X != nil && (item.X == nil || editing.RoundSourceCoordinate(*source.X) != editing.RoundSourceCoordinate(*item.X))) ||
			(source.Y != nil && (item.Y == nil || editing.RoundSourceCoordinate(*source.Y) != editing.RoundSourceCoordinate(*item.Y))) ||
			(source.PositionType != nil && (item.PositionType == nil || *source.PositionType != *item.PositionType)) {
			stats.PositionFixed++
		}
	}
	return stats
}

type translationRepairStats struct {
	DroppedUnknown   int
	DroppedDuplicate int
	DroppedBlank     int
	StrippedFields   int
	RegeneratedKeys  int
}

func (s translationRepairStats) Any() bool {
	return s.DroppedUnknown+s.DroppedDuplicate+s.DroppedBlank+s.StrippedFields+s.RegeneratedKeys > 0
}

func repairTranslationResult(input Input, raw ModelResult) (ModelResult, translationRepairStats) {
	known := make(map[int64]bool, len(input.Sources))
	for _, source := range input.Sources {
		known[source.Source.ID] = true
	}
	seen := make(map[int64]bool, len(input.Sources))
	keys := make(map[string]bool, len(raw.Items))
	items := make([]Item, 0, len(raw.Items))
	var stats translationRepairStats
	for _, item := range raw.Items {
		if item.SourceID == nil || !known[*item.SourceID] {
			stats.DroppedUnknown++
			continue
		}
		if seen[*item.SourceID] {
			stats.DroppedDuplicate++
			continue
		}
		if strings.TrimSpace(item.Translation) == "" {
			stats.DroppedBlank++
			continue
		}
		seen[*item.SourceID] = true
		if item.Content != nil || item.X != nil || item.Y != nil || item.PositionType != nil || item.Order != nil {
			stats.StrippedFields++
		}
		item.Content, item.X, item.Y, item.PositionType, item.Order = nil, nil, nil, nil, nil
		if item.ItemKey == "" || keys[item.ItemKey] {
			base := "translation:" + strconv.FormatInt(*item.SourceID, 10)
			item.ItemKey = base
			for suffix := 2; keys[item.ItemKey]; suffix++ {
				item.ItemKey = base + ":" + strconv.Itoa(suffix)
			}
			stats.RegeneratedKeys++
		}
		keys[item.ItemKey] = true
		items = append(items, item)
		if len(items) == MaxModelItems {
			break
		}
	}
	return ModelResult{Items: items}, stats
}

type termRepairStats struct {
	DroppedBlank     int
	DroppedDuplicate int
	DroppedInvalid   int
	DroppedOverflow  int
}

func (s termRepairStats) Any() bool {
	return s.DroppedBlank+s.DroppedDuplicate+s.DroppedInvalid > 0
}

func repairProposedTerms(values []ProposedTerm) ([]ProposedTerm, termRepairStats) {
	out := make([]ProposedTerm, 0, len(values))
	seen := make(map[string]bool, len(values))
	var stats termRepairStats
	for _, value := range values {
		if strings.TrimSpace(value.Source) == "" || strings.TrimSpace(value.Target) == "" {
			stats.DroppedBlank++
			continue
		}
		if seen[value.Source] {
			stats.DroppedDuplicate++
			continue
		}
		if err := (terminology.Draft{Source: value.Source, Target: value.Target, Tip: value.Tip, Type: value.Type}).Validate(); err != nil {
			stats.DroppedInvalid++
			continue
		}
		seen[value.Source] = true
		out = append(out, value)
	}
	return out, stats
}

type checkRepairStats struct {
	DroppedUnknown   int
	DroppedInvalid   int
	DroppedDuplicate int
	DroppedOverflow  int
}

func (s checkRepairStats) Any() bool {
	return s.DroppedUnknown+s.DroppedInvalid+s.DroppedDuplicate+s.DroppedOverflow > 0
}

func repairCheckFindings(lines []CheckLine, values []TextCheckFinding) ([]TextCheckFinding, checkRepairStats) {
	targets := make(map[int64]string, len(lines))
	for _, line := range lines {
		targets[line.SourceID] = line.Target
	}
	type identity struct {
		SourceID int64
		Kind     string
		Before   string
		After    string
	}
	seen := make(map[identity]bool, len(values))
	out := make([]TextCheckFinding, 0, len(values))
	var stats checkRepairStats
	for _, value := range values {
		target, ok := targets[value.SourceID]
		if !ok {
			stats.DroppedUnknown++
			continue
		}
		if (value.Kind != "term" && value.Kind != "typo") || value.Before == "" || value.Before == value.After || !strings.Contains(target, value.Before) {
			stats.DroppedInvalid++
			continue
		}
		key := identity{value.SourceID, value.Kind, value.Before, value.After}
		if seen[key] {
			stats.DroppedDuplicate++
			continue
		}
		if len(out) == MaxCheckFindings {
			stats.DroppedOverflow++
			continue
		}
		seen[key] = true
		out = append(out, value)
	}
	return out, stats
}
