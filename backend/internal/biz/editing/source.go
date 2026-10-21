package editing

import (
	"math"
	"sort"
	"strings"
	"unicode/utf8"

	"poncis/backend/internal/biz"
)

// Source is original text and its optional marker, not a transport or database row. The project
// and requirement are derived on read: a blank line of a text page is a separator, everything else
// is required.
type Source struct {
	ID           int64
	ProjectID    int64
	PageID       int64
	Order        int64
	Raw          string
	X            *float64
	Y            *float64
	PositionType *string
	Requirement  string
	Translation  *Translation
	Proof        *Proof
}

// DerivedRequirement is the only original-line classification. It accepts no client input: a text
// page line whose raw value is entirely Unicode whitespace is a separator; every other line is
// required.
func DerivedRequirement(kind, raw string) string {
	if kind == "text" && strings.TrimSpace(raw) == "" {
		return "separator"
	}
	return "required"
}

// SourcePage is one locked source with its independent current translation and proof.
// A nil saved-text pointer means no record; an empty saved text remains a record.
type SourcePage struct {
	Source          Source
	Kind            string
	ProjectArchived bool
}

// Writable keeps source writes on a live project; an archived project refuses every change.
func (p SourcePage) Writable() error {
	if p.ProjectArchived {
		return &biz.Error{Code: biz.CodeConflict, Message: "Project is archived"}
	}
	return nil
}

type SourcePatch struct {
	Raw           *string
	X             *float64
	Y             *float64
	ClearPosition bool
	PositionType  *string
	Order         *int64
}

// Validate applies the rules an original text line must satisfy. The page kind is not an input:
// classification is derived separately by DerivedRequirement.
func (s Source) Validate() error {
	if s.Order < 0 {
		return &biz.Error{Code: biz.CodeInvalid, Message: "Source order must be a positive position"}
	}
	if utf8.RuneCountInString(s.Raw) > MaxBodyCharacters {
		return &biz.Error{Code: biz.CodeInvalid, Message: "每条原文最多允许 1,000 个字符，请缩短内容后保存。"}
	}
	if (s.X == nil) != (s.Y == nil) {
		return &biz.Error{Code: biz.CodeInvalid, Message: "Both marker coordinates are required"}
	}
	if s.X != nil && (!normalized(*s.X) || !normalized(*s.Y)) {
		return &biz.Error{Code: biz.CodeInvalid, Message: "Coordinates must be normalized"}
	}
	if s.PositionType != nil && *s.PositionType != "inside" && *s.PositionType != "outside" {
		return &biz.Error{Code: biz.CodeInvalid, Message: "Invalid position type"}
	}
	return nil
}

// normalized reports whether a marker coordinate is a real number inside the page.
func normalized(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0) && value >= 0 && value <= 1
}

// RoundSourceCoordinate fixes the precision of a previously validated page-relative coordinate.
func RoundSourceCoordinate(value float64) float64 {
	return math.Round(value*10000) / 10000
}

// RoundSourceCoordinatePointer preserves an absent marker while fixing the precision of a
// present one. Provider and business projections share this exact nil/rounding boundary.
func RoundSourceCoordinatePointer(value *float64) *float64 {
	if value == nil {
		return nil
	}
	return new(RoundSourceCoordinate(*value))
}

// withRoundedPosition copies marker pointers after validation, without changing caller input.
func (s Source) withRoundedPosition() Source {
	if s.X != nil {
		s.X = new(RoundSourceCoordinate(*s.X))
		s.Y = new(RoundSourceCoordinate(*s.Y))
	}
	return s
}

// Apply turns one patch into the next original text plus the consistency work it needs. An
// archived project is read-only. The patch's own pointers are copied, never stored or written
// through, so the caller's request stays untouched.
func (p SourcePage) Apply(in SourcePatch) (Source, error) {
	if p.ProjectArchived {
		return Source{}, &biz.Error{Code: biz.CodeConflict, Message: "Project is archived"}
	}
	if in.Order != nil && *in.Order < 1 {
		return Source{}, &biz.Error{Code: biz.CodeInvalid, Message: "Source order must be a positive position"}
	}
	next := p.Source
	if in.Raw != nil {
		next.Raw = *in.Raw
	}
	if in.ClearPosition {
		next.X, next.Y = nil, nil
	} else {
		if in.X != nil {
			next.X = new(*in.X)
		}
		if in.Y != nil {
			next.Y = new(*in.Y)
		}
	}
	if in.PositionType != nil {
		next.PositionType = new(*in.PositionType)
	}
	if in.Order != nil {
		next.Order = *in.Order
	}
	next.Requirement = DerivedRequirement(p.Kind, next.Raw)
	if err := next.Validate(); err != nil {
		return Source{}, err
	}
	return next.withRoundedPosition(), nil
}

// ArrangeSources applies all requested positions to one final page layout. Unspecified entries
// keep their relative order; callers append new entries to the input so they naturally follow them.
func ArrangeSources(sources []Source, requested map[int64]int64) ([]Source, error) {
	current := append([]Source{}, sources...)
	sort.SliceStable(current, func(i, j int) bool {
		if current[i].Order == current[j].Order {
			return current[i].ID < current[j].ID
		}
		return current[i].Order < current[j].Order
	})
	known := make(map[int64]bool, len(current))
	for _, value := range current {
		if value.ID <= 0 || known[value.ID] {
			return nil, invalidSourceOrder()
		}
		known[value.ID] = true
	}
	layout := make([]Source, len(current))
	for id, position := range requested {
		if !known[id] || position < 1 || position > int64(len(layout)) || layout[position-1].ID != 0 {
			return nil, invalidSourceOrder()
		}
		layout[position-1].ID = id
	}
	next := 0
	for _, value := range current {
		if position, explicit := requested[value.ID]; explicit {
			layout[position-1] = value
			continue
		}
		for layout[next].ID != 0 {
			next++
		}
		layout[next] = value
		next++
	}
	for i := range layout {
		layout[i].Order = int64(i + 1)
	}
	return layout, nil
}

func invalidSourceOrder() error {
	return &biz.Error{Code: biz.CodeInvalid, Message: "Source orders must be unique positions within the saved page"}
}

func sourceIDs(sources []Source) []int64 {
	ids := make([]int64, len(sources))
	for i, source := range sources {
		ids[i] = source.ID
	}
	return ids
}
