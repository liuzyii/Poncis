package automation

import (
	"math"
	"sort"
	"strconv"
	"strings"

	"poncis/backend/internal/biz/editing"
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
