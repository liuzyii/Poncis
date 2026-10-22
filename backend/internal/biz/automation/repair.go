package automation

import (
	"math"
	"sort"
	"strconv"
	"strings"

	"poncis/backend/internal/biz/editing"
	"poncis/backend/internal/biz/terminology"
)

// repairAnalysisResult keeps model extraction usable when the provider omits,
// reorders or blanks a saved identity. Captured identity, position and relative
// order are authoritative; model text is retained when it is nonblank. New
// entries are inserted only when their complete geometry is valid.
func repairAnalysisResult(sources []editing.Source, raw ModelResult) ModelResult {
	known := make(map[int64]editing.Source, len(sources))
	for _, source := range sources {
		known[source.ID] = source
	}
	bySource := make(map[int64]Item, len(sources))
	newItems := make([]Item, 0)
	for _, item := range raw.Items {
		if item.SourceID == nil {
			if validNewAnalysisItem(item) {
				newItems = append(newItems, item)
			}
			continue
		}
		if _, ok := known[*item.SourceID]; !ok {
			continue
		}
		if _, seen := bySource[*item.SourceID]; seen {
			continue
		}
		bySource[*item.SourceID] = item
	}

	type placed struct {
		item       Item
		modelOrder int64
	}
	entries := make([]placed, 0, len(sources)+len(newItems))
	modelOrder := make(map[int64]int64, len(bySource))
	for _, source := range sources {
		item, ok := bySource[source.ID]
		if ok && item.Order != nil {
			modelOrder[source.ID] = *item.Order
		}
		content := source.Raw
		if ok && item.Content != nil {
			if strings.TrimSpace(*item.Content) != "" {
				content = *item.Content
			} else {
				content = strings.TrimSpace(source.Raw)
			}
		}
		id := source.ID
		x, y, positionType := source.X, source.Y, source.PositionType
		if ok {
			if x == nil {
				x = item.X
			}
			if y == nil {
				y = item.Y
			}
			if positionType == nil {
				positionType = item.PositionType
			}
		}
		entries = append(entries, placed{item: Item{
			ItemKey:      "existing:" + strconv.FormatInt(id, 10),
			SourceID:     &id,
			Content:      &content,
			X:            x,
			Y:            y,
			PositionType: positionType,
		}, modelOrder: modelOrder[source.ID]})
	}

	sort.SliceStable(newItems, func(i, j int) bool {
		left, right := int64(0), int64(0)
		if newItems[i].Order != nil {
			left = *newItems[i].Order
		}
		if newItems[j].Order != nil {
			right = *newItems[j].Order
		}
		if left == 0 {
			return false
		}
		if right == 0 {
			return true
		}
		return left < right
	})
	for index, item := range newItems {
		order := int64(0)
		if item.Order != nil {
			order = *item.Order
		}
		insert := len(entries)
		if order > 0 {
			for i, existing := range entries {
				if existing.modelOrder > 0 && existing.modelOrder > order {
					insert = i
					break
				}
			}
		}
		item.ItemKey = "new:" + strconv.Itoa(index)
		item.Order = nil
		item.Translation = ""
		entries = append(entries, placed{})
		copy(entries[insert+1:], entries[insert:])
		entries[insert] = placed{item: item, modelOrder: order}
	}

	result := ModelResult{Items: make([]Item, len(entries))}
	for index, entry := range entries {
		order := int64(index + 1)
		entry.item.Order = &order
		result.Items[index] = entry.item
	}
	return result
}

func validNewAnalysisItem(item Item) bool {
	if item.Content == nil || strings.TrimSpace(*item.Content) == "" || item.Translation != "" ||
		item.X == nil || item.Y == nil || item.PositionType == nil {
		return false
	}
	if math.IsNaN(*item.X) || math.IsInf(*item.X, 0) || math.IsNaN(*item.Y) || math.IsInf(*item.Y, 0) ||
		*item.X < 0 || *item.X > 1 || *item.Y < 0 || *item.Y > 1 {
		return false
	}
	if *item.PositionType != "inside" && *item.PositionType != "outside" {
		return false
	}
	return true
}

type analysisRepairStats struct {
	Omitted          int
	Reordered        int
	BlankFilled      int
	PositionFixed    int
	NewDropped       int
	UnknownDropped   int
	DuplicateDropped int
}

func (s analysisRepairStats) Any() bool {
	return s.Omitted+s.Reordered+s.BlankFilled+s.PositionFixed+s.NewDropped+s.UnknownDropped+s.DuplicateDropped > 0
}

func describeAnalysisRepairs(sources []editing.Source, raw, _ ModelResult) analysisRepairStats {
	known := make(map[int64]editing.Source, len(sources))
	for _, source := range sources {
		known[source.ID] = source
	}
	existing := make(map[int64]Item, len(sources))
	var stats analysisRepairStats
	for _, item := range raw.Items {
		if item.SourceID == nil {
			if !validNewAnalysisItem(item) {
				stats.NewDropped++
			}
			continue
		}
		source, ok := known[*item.SourceID]
		if !ok {
			stats.UnknownDropped++
			continue
		}
		if _, duplicate := existing[*item.SourceID]; duplicate {
			stats.DuplicateDropped++
			continue
		}
		existing[*item.SourceID] = item
		if source.Raw != "" && (item.Content == nil || strings.TrimSpace(*item.Content) == "") {
			stats.BlankFilled++
		}
		if source.X != nil || source.Y != nil || source.PositionType != nil {
			if item.X == nil || item.Y == nil || item.PositionType == nil ||
				(source.X != nil && editing.RoundSourceCoordinate(*source.X) != editing.RoundSourceCoordinate(*item.X)) ||
				(source.Y != nil && editing.RoundSourceCoordinate(*source.Y) != editing.RoundSourceCoordinate(*item.Y)) ||
				(source.PositionType != nil && *source.PositionType != *item.PositionType) {
				stats.PositionFixed++
			}
		}
	}
	previous := int64(0)
	for _, source := range sources {
		item, ok := existing[source.ID]
		if !ok {
			stats.Omitted++
			continue
		}
		if item.Order == nil || *item.Order <= previous {
			stats.Reordered++
		} else {
			previous = *item.Order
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
