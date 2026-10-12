package editing

import (
	"math"
	"strings"

	"poncis/backend/internal/biz"
)

// Source is original text and its optional marker, not a transport or database row.
type Source struct {
	ID             int64
	ProjectID      int64
	FileVersionID  int64
	OrderKey       int64
	Content        string
	X              *float64
	Y              *float64
	PositionType   *string
	LineBreakAfter *bool
	Requirement    string
	Archived       bool
	TextVersion    int64
	Version        int64
}

// SourcePage is the locked write projection. Historical pages remain readable elsewhere.
type SourcePage struct {
	Source         Source
	Kind           string
	FileArchived   bool
	CurrentVersion bool
}

// Writable keeps comment writes on live original lines; restoring an archived source is separate.
func (p SourcePage) Writable() error {
	if p.Source.Archived {
		return &biz.Error{Code: biz.CodeConflict, Message: "Source is archived"}
	}
	if p.FileArchived || !p.CurrentVersion {
		return &biz.Error{Code: biz.CodeConflict, Message: "Original text is archived or no longer current"}
	}
	return nil
}

type SourcePatch struct {
	ExpectedVersion int64
	Content         *string
	X               *float64
	Y               *float64
	ClearPosition   bool
	PositionType    *string
	LineBreakAfter  *bool
	OrderKey        *int64
	Requirement     *string
	Archived        *bool
}

// SourceChange tells persistence which consistency work belongs to this single edit.
type SourceChange struct {
	Value         Source
	OrderPosition *int64
	TextChanged   bool
	Structural    bool
	CompactOrder  bool
}

const maxSourceBytes = 100000

// Validate applies the rules an original text line must satisfy for its page kind.
func (s Source) Validate(kind string) error {
	if s.OrderKey < 0 {
		return &biz.Error{Code: biz.CodeInvalid, Message: "Source order must be a positive position"}
	}
	if len(s.Content) > maxSourceBytes {
		return &biz.Error{Code: biz.CodeInvalid, Message: "Source content too large"}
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
	if s.Requirement == "" {
		return &biz.Error{Code: biz.CodeInvalid, Message: "Requirement required"}
	}
	if s.Requirement != "required" && s.Requirement != "separator" && s.Requirement != "ignored" {
		return &biz.Error{Code: biz.CodeInvalid, Message: "Invalid requirement"}
	}
	if kind == "text" && strings.TrimSpace(s.Content) == "" && s.Requirement == "required" {
		return &biz.Error{Code: biz.CodeInvalid, Message: "Empty text lines must be separators"}
	}
	return nil
}

// normalized reports whether a marker coordinate is a real number inside the page.
func normalized(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0) && value >= 0 && value <= 1
}

// Apply turns one patch into the next original text plus the consistency work it needs. A
// historical page is read-only; an archived line can only be restored. The patch's own pointers
// are copied, never stored or written through, so the caller's request stays untouched.
func (p SourcePage) Apply(in SourcePatch) (SourceChange, error) {
	if p.FileArchived || !p.CurrentVersion {
		return SourceChange{}, &biz.Error{Code: biz.CodeConflict, Message: "Original text is archived or no longer current"}
	}
	if in.ExpectedVersion < 1 {
		return SourceChange{}, &biz.Error{Code: biz.CodeInvalid, Message: "expected_version required"}
	}
	if in.ExpectedVersion != p.Source.Version {
		return SourceChange{}, &biz.Error{Code: biz.CodeConflict, Message: "Source version changed"}
	}
	if in.OrderKey != nil && *in.OrderKey < 1 {
		return SourceChange{}, &biz.Error{Code: biz.CodeInvalid, Message: "Source order must be a positive position"}
	}
	if p.Source.Archived && (in.Archived == nil || *in.Archived) {
		return SourceChange{}, &biz.Error{Code: biz.CodeConflict, Message: "An archived line can only be restored"}
	}
	next := p.Source
	textChanged := in.Content != nil && *in.Content != next.Content
	structural := in.OrderKey != nil || in.Requirement != nil || in.Archived != nil
	previousRequirement := next.Requirement
	if in.Content != nil {
		next.Content = *in.Content
	}
	if textChanged {
		next.TextVersion++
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
	if in.LineBreakAfter != nil {
		next.LineBreakAfter = new(*in.LineBreakAfter)
	}
	if in.OrderKey != nil {
		next.OrderKey = *in.OrderKey
	}
	if in.Requirement != nil {
		next.Requirement = *in.Requirement
	}
	if in.Archived != nil {
		next.Archived = *in.Archived
	}
	// A text page derives its requirement from the text unless the patch states one, and that
	// automatic transition is structural like an explicit requirement edit.
	if p.Kind == "text" && in.Content != nil && in.Requirement == nil {
		if strings.TrimSpace(next.Content) == "" {
			next.Requirement = "separator"
		} else if next.Requirement == "separator" {
			next.Requirement = "required"
		}
	}
	structural = structural || next.Requirement != previousRequirement
	if err := next.Validate(p.Kind); err != nil {
		return SourceChange{}, err
	}
	var orderPosition *int64
	if in.OrderKey != nil {
		orderPosition = new(*in.OrderKey)
	}
	return SourceChange{
		Value:         next,
		OrderPosition: orderPosition,
		TextChanged:   textChanged,
		Structural:    structural,
		CompactOrder:  in.Archived != nil && *in.Archived,
	}, nil
}
