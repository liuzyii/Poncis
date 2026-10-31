package automation

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	"poncis/backend/internal/biz/editing"
)

// assembleRecognition assigns application keys and order to a new page. The
// model supplies only text and position, never identities or insertion targets.
func assembleRecognition(answer PageRecognition) (ModelResult, error) {
	if len(answer.Items) > MaxModelItems {
		return ModelResult{}, fmt.Errorf("%w: too many recognized entries", ErrInvalidModelOutput)
	}
	result := ModelResult{Items: make([]Item, 0, len(answer.Items))}
	for i, original := range answer.Items {
		if strings.TrimSpace(original.Content) == "" || utf8.RuneCountInString(original.Content) > editing.MaxBodyCharacters {
			return ModelResult{}, fmt.Errorf("%w: entry %d: original text is blank or exceeds the character limit", ErrInvalidModelOutput, i)
		}
		if original.X == nil || original.Y == nil || original.PositionType == nil ||
			!recognitionCoordinate(*original.X) || !recognitionCoordinate(*original.Y) ||
			(*original.PositionType != "inside" && *original.PositionType != "outside") {
			return ModelResult{}, fmt.Errorf("%w: entry %d has incomplete or invalid positioning", ErrInvalidModelOutput, i)
		}
		result.Items = append(result.Items, Item{
			ItemKey: "new:" + strconv.Itoa(i), Order: new(int64(i + 1)), Content: new(original.Content),
			X: editing.RoundSourceCoordinatePointer(original.X), Y: editing.RoundSourceCoordinatePointer(original.Y), PositionType: new(*original.PositionType),
		})
	}
	return result, nil
}

func recognitionCoordinate(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0) && value >= 0 && value <= 1
}
