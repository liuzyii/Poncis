package automation

import (
	"strconv"
	"strings"

	"poncis/backend/internal/biz/terminology"
)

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
	targets := make(map[checkTextKey]string, len(lines))
	for _, line := range lines {
		targets[checkTextKey{line.SourceID, line.Field}] = line.Target
	}
	type identity struct {
		SourceID int64
		Field    string
		Kind     string
		Before   string
		After    string
	}
	seen := make(map[identity]bool, len(values))
	out := make([]TextCheckFinding, 0, len(values))
	var stats checkRepairStats
	for _, value := range values {
		target, ok := targets[checkTextKey{value.SourceID, value.Field}]
		if !ok {
			stats.DroppedUnknown++
			continue
		}
		if (value.Kind != "term" && value.Kind != "typo") || value.Before == "" || value.Before == value.After || !strings.Contains(target, value.Before) {
			stats.DroppedInvalid++
			continue
		}
		key := identity{value.SourceID, value.Field, value.Kind, value.Before, value.After}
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
