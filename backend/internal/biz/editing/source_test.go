package editing

import (
	"errors"
	"math"
	"poncis/backend/internal/biz"
	"strings"
	"testing"
)

func pointer[T any](v T) *T { return &v }
func originalPage() SourcePage {
	return SourcePage{Source: Source{ID: 466561496, ProjectID: 703916114, FileVersionID: 2170419830, OrderKey: 2, Content: "原文", X: pointer(0.2), Y: pointer(0.3), Requirement: "required", TextVersion: 3, Version: 4}, Kind: "image", CurrentVersion: true}
}
func TestOriginalEditsDistinguishTextMarkersAndStructure(t *testing.T) {
	p := originalPage()
	marker, err := p.Apply(SourcePatch{ExpectedVersion: 4, X: pointer(0.6), Y: pointer(0.7)})
	if err != nil || marker.TextChanged || marker.Structural || marker.Value.TextVersion != 3 || marker.Value.Version != 4 {
		t.Fatalf("marker edit changed text/structure: %+v %v", marker, err)
	}
	if *p.Source.X != 0.2 || *p.Source.Y != 0.3 {
		t.Fatal("patch mutated input marker")
	}
	text, err := p.Apply(SourcePatch{ExpectedVersion: 4, Content: pointer("新原文")})
	if err != nil || !text.TextChanged || text.Value.TextVersion != 4 || text.Structural {
		t.Fatalf("text edit failed: %+v %v", text, err)
	}
	identical, err := p.Apply(SourcePatch{ExpectedVersion: 4, Content: pointer("原文")})
	if err != nil || identical.TextChanged || identical.Value.TextVersion != 3 {
		t.Fatal("identical text advanced text version")
	}
	clear, err := p.Apply(SourcePatch{ExpectedVersion: 4, ClearPosition: true, X: pointer(0.6), Y: pointer(0.7)})
	if err != nil || clear.Value.X != nil || clear.Value.Y != nil || p.Source.X == nil {
		t.Fatal("explicit clear was not authoritative or mutated input")
	}
	removed, err := p.Apply(SourcePatch{ExpectedVersion: 4, Archived: pointer(true)})
	if err != nil || !removed.Value.Archived || !removed.Structural || !removed.CompactOrder {
		t.Fatal("deletion did not request atomic renumbering")
	}
	position := int64(5)
	moved, err := p.Apply(SourcePatch{ExpectedVersion: 4, OrderKey: &position})
	if err != nil || moved.OrderPosition == nil || *moved.OrderPosition != 5 || !moved.Structural || moved.TextChanged {
		t.Fatalf("explicit order intent lost: %+v %v", moved, err)
	}
	position = 9
	if *moved.OrderPosition != 5 {
		t.Fatal("accepted order position aliases caller input")
	}
}
func TestOriginalTextWhitespaceTransitions(t *testing.T) {
	p := originalPage()
	p.Kind = "text"
	gap, err := p.Apply(SourcePatch{ExpectedVersion: 4, Content: pointer(" \t\n")})
	if err != nil || gap.Value.Requirement != "separator" || !gap.Structural || !gap.TextChanged {
		t.Fatalf("whitespace transition wrong: %+v %v", gap, err)
	}
	p.Source = gap.Value
	filled, err := p.Apply(SourcePatch{ExpectedVersion: 4, Content: pointer("text")})
	if err != nil || filled.Value.Requirement != "required" || !filled.Structural {
		t.Fatalf("filled separator transition wrong: %+v %v", filled, err)
	}
	explicit, err := p.Apply(SourcePatch{ExpectedVersion: 4, Content: pointer("text"), Requirement: pointer("ignored")})
	if err != nil || explicit.Value.Requirement != "ignored" {
		t.Fatal("automatic transition overrode explicit requirement")
	}
}
func TestOriginalPatchRejectsStaleUnavailableAndInvalidValues(t *testing.T) {
	cases := []struct {
		name    string
		prepare func(*SourcePage)
		patch   SourcePatch
		code    biz.Code
	}{
		{"stale", nil, SourcePatch{ExpectedVersion: 3}, biz.CodeConflict},
		{"missing version", nil, SourcePatch{}, biz.CodeInvalid},
		{"archived page", func(p *SourcePage) { p.FileArchived = true }, SourcePatch{ExpectedVersion: 4}, biz.CodeConflict},
		{"historical page", func(p *SourcePage) { p.CurrentVersion = false }, SourcePatch{ExpectedVersion: 4}, biz.CodeConflict},
		{"archived source", func(p *SourcePage) { p.Source.Archived = true }, SourcePatch{ExpectedVersion: 4, Content: pointer("text")}, biz.CodeConflict},
		{"nan", nil, SourcePatch{ExpectedVersion: 4, X: pointer(math.NaN())}, biz.CodeInvalid},
		{"infinity", nil, SourcePatch{ExpectedVersion: 4, Y: pointer(math.Inf(1))}, biz.CodeInvalid},
		{"range", nil, SourcePatch{ExpectedVersion: 4, X: pointer(-0.1)}, biz.CodeInvalid},
		{"half marker", func(p *SourcePage) { p.Source.X = nil; p.Source.Y = nil }, SourcePatch{ExpectedVersion: 4, X: pointer(0.5)}, biz.CodeInvalid},
		{"position", nil, SourcePatch{ExpectedVersion: 4, PositionType: pointer("other")}, biz.CodeInvalid},
		{"requirement", nil, SourcePatch{ExpectedVersion: 4, Requirement: pointer("")}, biz.CodeInvalid},
		{"zero order", nil, SourcePatch{ExpectedVersion: 4, OrderKey: pointer(int64(0))}, biz.CodeInvalid},
		{"negative order", nil, SourcePatch{ExpectedVersion: 4, OrderKey: pointer(int64(-2))}, biz.CodeInvalid},
		{"character limit", nil, SourcePatch{ExpectedVersion: 4, Content: pointer(strings.Repeat("あ", MaxBodyCharacters+1))}, biz.CodeInvalid},
		{"blank required text", func(p *SourcePage) { p.Kind = "text" }, SourcePatch{ExpectedVersion: 4, Content: pointer(" "), Requirement: pointer("required")}, biz.CodeInvalid},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := originalPage()
			if tc.prepare != nil {
				tc.prepare(&p)
			}
			_, err := p.Apply(tc.patch)
			var failure *biz.Error
			if !errors.As(err, &failure) || failure.Code != tc.code {
				t.Fatalf("want %s, got %v", tc.code, err)
			}
		})
	}
	p := originalPage()
	p.Source.Archived = true
	restored, err := p.Apply(SourcePatch{ExpectedVersion: 4, Archived: pointer(false)})
	if err != nil || restored.Value.Archived || restored.CompactOrder {
		t.Fatal("explicit restore of current original was rejected")
	}
}
