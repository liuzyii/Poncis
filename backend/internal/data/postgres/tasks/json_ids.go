package tasks

import (
	"encoding/json"
	"strconv"
)

// jsonID preserves entity precision in durable JSON containers, where the struct
// field's string option cannot apply to slice elements or map values.
type jsonID int64

func (id jsonID) MarshalJSON() ([]byte, error) {
	return []byte(`"` + strconv.FormatInt(int64(id), 10) + `"`), nil
}

// Read the earlier numeric receipt format as well, without converting via float64.
func (id *jsonID) UnmarshalJSON(raw []byte) error {
	var number json.Number
	if err := json.Unmarshal(raw, &number); err != nil {
		return err
	}
	value, err := number.Int64()
	if err != nil {
		return err
	}
	*id = jsonID(value)
	return nil
}
