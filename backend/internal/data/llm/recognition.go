package llm

import (
	"encoding/json"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"poncis/backend/internal/biz/automation"
	"poncis/backend/internal/biz/editing"
)

type recognitionPosition struct {
	X            *float64 `json:"x"`
	Y            *float64 `json:"y"`
	PositionType *string  `json:"position_type"`
}

type recognitionExisting struct {
	SourceID *string         `json:"source_id"`
	Content  *string         `json:"content"`
	Position json.RawMessage `json:"position"`
}

type recognitionDiscovery struct {
	BeforeSourceID *string `json:"before_source_id"`
	Content        *string `json:"content"`
	recognitionPosition
}

func recognitionSourcesInOrder(sources []automation.ProviderSource) []automation.ProviderSource {
	sources = slices.Clone(sources)
	sort.SliceStable(sources, func(i, j int) bool { return sources[i].Order < sources[j].Order })
	return sources
}

// decodeRecognitionAnswer validates the complete provider answer before building
// a result. Saved IDs, positions and relative order come from the captured input.
func decodeRecognitionAnswer(answer string, sources []automation.ProviderSource) (automation.ModelResult, error) {
	if err := checkRecognitionJSONFields(answer); err != nil {
		return automation.ModelResult{}, err
	}
	var output struct {
		Existing   *[]*recognitionExisting  `json:"existing"`
		Discovered *[]*recognitionDiscovery `json:"discovered"`
	}
	if err := decodeOutput(answer, &output); err != nil {
		return automation.ModelResult{}, err
	}
	if output.Existing == nil || output.Discovered == nil {
		return automation.ModelResult{}, recognitionError("requires existing and discovered arrays")
	}
	if len(*output.Existing)+len(*output.Discovered) > automation.MaxModelItems {
		return automation.ModelResult{}, recognitionContractError("result_count", 0, "Combined existing and discovered entries exceed the page limit")
	}
	sources = recognitionSourcesInOrder(sources)
	known := make(map[int64]automation.ProviderSource, len(sources))
	for _, source := range sources {
		known[source.ID] = source
	}
	existing := make(map[int64]automation.Item, len(sources))
	for _, entry := range *output.Existing {
		if entry == nil {
			return automation.ModelResult{}, recognitionError("existing entry must be an object")
		}
		id, err := parseSourceReference(entry.SourceID, false)
		if err != nil {
			return automation.ModelResult{}, err
		}
		source, ok := known[*id]
		if !ok {
			return automation.ModelResult{}, recognitionContractError("source_reference", *id, "Existing entry references an unknown saved source")
		}
		if _, duplicate := existing[*id]; duplicate {
			return automation.ModelResult{}, recognitionContractError("source_reference", *id, "Each saved source must occur exactly once in existing")
		}
		if err := validateRecognitionText(entry.Content, *id); err != nil {
			return automation.ModelResult{}, err
		}
		item := automation.Item{SourceID: id, Content: entry.Content, X: source.X, Y: source.Y, PositionType: source.PositionType}
		completePosition := source.X != nil && source.Y != nil && source.PositionType != nil
		if len(entry.Position) == 0 || (completePosition && string(entry.Position) != "null") {
			return automation.ModelResult{}, recognitionContractError("source_position", *id, "Existing entry requires position; use null when saved coordinates and position_type are complete")
		}
		if !completePosition {
			var position *recognitionPosition
			if err := decodeOutput(string(entry.Position), &position); err != nil {
				return automation.ModelResult{}, err
			}
			if err := validateRecognitionPosition(position, *id); err != nil {
				return automation.ModelResult{}, err
			}
			// A partially positioned legacy source keeps every existing value.
			// Only missing fields are supplied by this recognition result.
			if item.X == nil {
				item.X = position.X
			}
			if item.Y == nil {
				item.Y = position.Y
			}
			if item.PositionType == nil {
				item.PositionType = position.PositionType
			}
		}
		existing[*id] = item
	}
	for _, source := range sources {
		if _, ok := existing[source.ID]; !ok {
			return automation.ModelResult{}, recognitionContractError("source_reference", source.ID, "Saved source is missing from existing; return every saved source exactly once")
		}
	}
	insertions := make(map[int64][]automation.Item)
	for _, entry := range *output.Discovered {
		if entry == nil {
			return automation.ModelResult{}, recognitionError("discovered entry must be an object")
		}
		anchor, err := parseSourceReference(entry.BeforeSourceID, true)
		if err != nil {
			return automation.ModelResult{}, err
		}
		var beforeID int64
		if anchor != nil {
			beforeID = *anchor
			if _, ok := known[beforeID]; !ok {
				return automation.ModelResult{}, recognitionContractError("reading_order", 0, "before_source_id must reference a saved source or be an empty string for the page end")
			}
		}
		if err := validateRecognitionText(entry.Content, 0); err != nil {
			return automation.ModelResult{}, err
		}
		if err := validateRecognitionPosition(&entry.recognitionPosition, 0); err != nil {
			return automation.ModelResult{}, err
		}
		insertions[beforeID] = append(insertions[beforeID], automation.Item{
			Content: entry.Content, X: entry.X, Y: entry.Y, PositionType: entry.PositionType,
		})
	}
	items := make([]automation.Item, 0, len(*output.Existing)+len(*output.Discovered))
	for _, source := range sources {
		items = append(items, insertions[source.ID]...)
		items = append(items, existing[source.ID])
	}
	items = append(items, insertions[0]...)
	for index := range items {
		item := &items[index]
		item.Order = new(int64(index + 1))
		item.ItemKey = "new:" + strconv.Itoa(index)
		if item.SourceID != nil {
			item.ItemKey = "existing:" + strconv.FormatInt(*item.SourceID, 10)
		}
	}
	return automation.ModelResult{Items: items}, nil
}

// encoding/json accepts repeated keys and case-insensitive struct fields. Check
// this protocol's lowercase names before decoding so a later field cannot erase
// an earlier discovery, identity, text or position.
func checkRecognitionJSONFields(answer string) error {
	decoder := json.NewDecoder(strings.NewReader(answer))
	decoder.UseNumber()
	var readValue func() error
	readValue = func() error {
		token, err := decoder.Token()
		if err != nil {
			return err
		}
		delimiter, container := token.(json.Delim)
		if !container {
			return nil
		}
		seen := make(map[string]bool)
		for decoder.More() {
			if delimiter == '{' {
				token, err := decoder.Token()
				if err != nil {
					return err
				}
				key, ok := token.(string)
				if !ok || key != strings.ToLower(key) || seen[key] {
					return recognitionContractError("json_fields", 0, "Use exact lowercase field names and return each field only once per object")
				}
				seen[key] = true
			}
			if err := readValue(); err != nil {
				return err
			}
		}
		_, err = decoder.Token()
		return err
	}
	return readValue()
}

func validateRecognitionText(content *string, id int64) error {
	if content == nil || strings.TrimSpace(*content) == "" {
		return recognitionContractError("original_text", id, "Every existing and discovered entry requires nonblank content")
	}
	if utf8.RuneCountInString(*content) > editing.MaxBodyCharacters {
		return recognitionContractError("original_text", id, "Recognized content exceeds the saved text limit")
	}
	return nil
}

func validateRecognitionPosition(position *recognitionPosition, id int64) error {
	if position == nil || position.X == nil || position.Y == nil || position.PositionType == nil {
		return recognitionContractError("source_position", id, "Position requires x, y and position_type")
	}
	for _, coordinate := range []float64{*position.X, *position.Y} {
		if math.IsNaN(coordinate) || math.IsInf(coordinate, 0) || coordinate < 0 || coordinate > 1 {
			return recognitionContractError("source_position", id, "Coordinates must be numbers between 0 and 1")
		}
	}
	if *position.PositionType != "inside" && *position.PositionType != "outside" {
		return recognitionContractError("source_position", id, "position_type must be inside or outside")
	}
	return nil
}

func recognitionContractError(strategy string, id int64, message string) error {
	return &automation.ValidationError{Strategy: strategy, SourceID: id, Message: message}
}
