package editing

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"

	"poncis/backend/internal/biz"
)

func pointer[T any](v T) *T { return &v }
func originalPage() SourcePage {
	return SourcePage{Source: Source{ID: 466561496, ProjectID: 703916114, PageID: 812119224, Order: 2, Raw: "原文", X: pointer(0.2), Y: pointer(0.3), Requirement: "required"}, Kind: "image"}
}
func TestOriginalEditsDistinguishTextMarkersAndStructure(t *testing.T) {
	p := originalPage()
	if _, err := p.Apply(SourcePatch{X: pointer(0.6), Y: pointer(0.7)}); err != nil {
		t.Fatalf("marker edit failed: %v", err)
	}
	if *p.Source.X != 0.2 || *p.Source.Y != 0.3 {
		t.Fatal("patch mutated input marker")
	}
	if _, err := p.Apply(SourcePatch{Raw: pointer("新原文")}); err != nil {
		t.Fatalf("text edit failed: %v", err)
	}
	if _, err := p.Apply(SourcePatch{Raw: pointer("原文")}); err != nil {
		t.Fatalf("identical text was rejected: %v", err)
	}
	clear, err := p.Apply(SourcePatch{ClearPosition: true, X: pointer(0.6), Y: pointer(0.7)})
	if err != nil || clear.X != nil || clear.Y != nil || p.Source.X == nil {
		t.Fatal("explicit clear was not authoritative or mutated input")
	}
	position := int64(5)
	moved, err := p.Apply(SourcePatch{Order: &position})
	if err != nil || moved.Order != 5 {
		t.Fatalf("explicit order intent lost: %+v %v", moved, err)
	}
	position = 9
	if moved.Order != 5 {
		t.Fatal("accepted order position aliases caller input")
	}
}

// A text page has exactly one derived classification; blank raw values are valid separators and
// stay stored as written. No client input and no ignored state exists.
func TestTextPageRequirementIsDerived(t *testing.T) {
	for _, raw := range []string{" ", "\t\n", "\u00a0", "\u3000", "\u2003\r\n"} {
		p := originalPage()
		p.Kind = "text"
		gap, err := p.Apply(SourcePatch{Raw: pointer(raw)})
		if err != nil || gap.Requirement != "separator" || gap.Raw != raw {
			t.Fatalf("blank text line %q was not kept as a separator: %+v %v", raw, gap, err)
		}
		p.Source = gap
		filled, err := p.Apply(SourcePatch{Raw: pointer("text")})
		if err != nil || filled.Requirement != "required" {
			t.Fatalf("filled separator did not become required: %+v %v", filled, err)
		}
	}
	image := originalPage()
	image.Source.Raw = ""
	blank, err := image.Apply(SourcePatch{Raw: pointer("  ")})
	if err != nil || blank.Requirement != "required" {
		t.Fatalf("image line requirement is not always required: %+v %v", blank, err)
	}
}

func TestDerivedRequirementUsesUnicodeWhitespace(t *testing.T) {
	for _, raw := range []string{"", " \t\r\n", "\u00a0\u3000"} {
		if got := DerivedRequirement("text", raw); got != "separator" {
			t.Fatalf("text %q: %s", raw, got)
		}
		if got := DerivedRequirement("image", raw); got != "required" {
			t.Fatalf("image %q: %s", raw, got)
		}
	}
	if got := DerivedRequirement("text", " 原文 "); got != "required" {
		t.Fatalf("non-blank text line: %s", got)
	}
}

func TestOriginalPatchRejectsUnavailableAndInvalidValues(t *testing.T) {
	cases := []struct {
		name    string
		prepare func(*SourcePage)
		patch   SourcePatch
		code    biz.Code
	}{
		{"archived page", func(p *SourcePage) { p.ProjectArchived = true }, SourcePatch{}, biz.CodeConflict},
		{"nan", nil, SourcePatch{X: pointer(math.NaN())}, biz.CodeInvalid},
		{"infinity", nil, SourcePatch{Y: pointer(math.Inf(1))}, biz.CodeInvalid},
		{"range", nil, SourcePatch{X: pointer(-0.1)}, biz.CodeInvalid},
		{"near lower edge", nil, SourcePatch{X: pointer(-0.00001)}, biz.CodeInvalid},
		{"near upper edge", nil, SourcePatch{Y: pointer(1.00001)}, biz.CodeInvalid},
		{"half marker", func(p *SourcePage) { p.Source.X = nil; p.Source.Y = nil }, SourcePatch{X: pointer(0.5)}, biz.CodeInvalid},
		{"position", nil, SourcePatch{PositionType: pointer("other")}, biz.CodeInvalid},
		{"zero order", nil, SourcePatch{Order: pointer(int64(0))}, biz.CodeInvalid},
		{"negative order", nil, SourcePatch{Order: pointer(int64(-2))}, biz.CodeInvalid},
		{"character limit", nil, SourcePatch{Raw: pointer(strings.Repeat("あ", MaxBodyCharacters+1))}, biz.CodeInvalid},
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
}

func TestSourceMarkerPrecisionIsSharedByEditAndBothCreationCommands(t *testing.T) {
	x, y := 0.123456789, 0.987654321
	if RoundSourceCoordinatePointer(nil) != nil {
		t.Fatal("absent coordinate gained a value")
	}
	if got := RoundSourceCoordinatePointer(&x); got == nil || *got != 0.1235 || x != 0.123456789 {
		t.Fatal("pointer rounding changed caller input or precision", got, x)
	}
	page := originalPage()
	updated, err := page.Apply(SourcePatch{X: &x, Y: &y})
	if err != nil || *updated.X != 0.1235 || *updated.Y != 0.9877 {
		t.Fatal("edit did not use four decimal places", updated, err)
	}
	if x != 0.123456789 || y != 0.987654321 || *page.Source.X != 0.2 {
		t.Fatal("rounding modified caller input")
	}
	for _, edge := range []float64{0, 1} {
		got, err := page.Apply(SourcePatch{X: &edge, Y: &edge})
		if err != nil || *got.X != edge || *got.Y != edge {
			t.Fatal("valid page edge changed", got, err)
		}
	}
	w := &saveOrderWriter{sources: map[int64]Source{}, next: 900}
	created, err := AddSource(context.Background(), w, SourceDraft{PageID: 11, Source: Source{X: &x, Y: &y}})
	if err != nil || *created.X != 0.1235 || *created.Y != 0.9877 {
		t.Fatal("single add did not use four decimal places", created, err)
	}
	r := &saveOrderRepository{sources: map[int64]Source{}}
	service, _ := NewService(r)
	result, err := service.Save(context.Background(), biz.Actor{ID: 9}, SaveCommand{ProjectID: 2, Pages: []PageEdits{{PageID: 11,
		Entries: []EntryEdits{{ClientKey: "new", Source: &SourcePatch{X: &x, Y: &y}}},
	}}})
	if err != nil || len(result.Pages) != 1 || len(result.Pages[0].Sources) != 1 {
		t.Fatal("page creation failed", result, err)
	}
	got := result.Pages[0].Sources[0]
	if *got.X != 0.1235 || *got.Y != 0.9877 || x != 0.123456789 || y != 0.987654321 {
		t.Fatal("page creation changed input or did not round", got)
	}
}
