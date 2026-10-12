package editing

import (
	"errors"
	"strings"
	"testing"
	"time"

	"poncis/backend/internal/biz"
)

func TestHumanSaveKeepsOneSharedCurrentText(t *testing.T) {
	by, first, old := int64(2105479234), int64(3826485738), int64(3268137618)
	when := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	base := Pair{
		Source:   SourceState{ID: 466561496, ProjectID: 4106060478, TextVersion: 3, CurrentVersion: true},
		TargetID: 845187144, TargetProjectID: 4106060478, Exists: true,
		Current: Translation{ID: 3419592236, ProjectID: 4106060478, SourceID: 466561496, TargetID: 845187144,
			ContributorID: first, Content: "旧译文", Selected: true, SelectorID: &by, SelectedAt: &when,
			SourceTextVersion: 3, Version: 8, UpdatedBy: &old},
	}
	for _, tc := range []struct {
		name          string
		content       string
		sourceVersion int64
		selected      bool
	}{
		{"same text retains proofreading", "旧译文", 3, true},
		{"changed text clears proofreading", "新译文", 3, false},
		{"clear text is allowed", "", 3, false},
		{"changed original invalidates proofreading", "旧译文", 4, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pair := base
			pair.Source.TextVersion = tc.sourceVersion
			got, err := pair.Save(biz.Actor{ID: int64(3859584638)}, tc.content)
			if err != nil {
				t.Fatal(err)
			}
			if got.ID != base.Current.ID || got.ContributorID != first || got.Content != tc.content || got.Version != base.Current.Version || got.SourceTextVersion != tc.sourceVersion {
				t.Fatalf("shared identity/content/version changed incorrectly: %+v", got)
			}
			if got.UpdatedBy == nil || *got.UpdatedBy != 3859584638 || got.Selected != tc.selected {
				t.Fatalf("incorrect attribution/proofreading: %+v", got)
			}
			if tc.selected {
				if got.SelectorID == nil || *got.SelectorID != by || got.SelectedAt == nil || !got.SelectedAt.Equal(when) {
					t.Fatal("unchanged save lost proofreader")
				}
			} else if got.SelectorID != nil || got.SelectedAt != nil {
				t.Fatal("stale proofreading metadata survived")
			}
			if !base.Current.Selected || *base.Current.UpdatedBy != old {
				t.Fatal("Save mutated the loaded snapshot")
			}
		})
	}
}

func TestNewCurrentTranslationCanStartEmpty(t *testing.T) {
	pair := Pair{Source: SourceState{ID: int64(466561496), ProjectID: int64(4106060478), TextVersion: 1, CurrentVersion: true}, TargetID: 845187144, TargetProjectID: int64(4106060478)}
	got, err := pair.Save(biz.Actor{ID: 358608495}, "")
	if err != nil {
		t.Fatal(err)
	}
	if got.SourceID != 466561496 || got.TargetID != 845187144 || got.ProjectID != 4106060478 || got.ContributorID != 358608495 || got.Selected || got.Version != 0 {
		t.Fatalf("incorrect initial state: %+v", got)
	}
}

func TestHumanSaveRejectsUnwritablePairs(t *testing.T) {
	base := Pair{Source: SourceState{ID: int64(466561496), ProjectID: int64(4106060478), TextVersion: 1, CurrentVersion: true}, TargetID: 845187144, TargetProjectID: int64(4106060478)}
	for _, tc := range []struct {
		name    string
		change  func(*Pair)
		content string
		code    biz.Code
	}{
		{"archived source", func(p *Pair) { p.Source.Archived = true }, "text", biz.CodeConflict},
		{"archived page", func(p *Pair) { p.Source.FileArchived = true }, "text", biz.CodeConflict},
		{"historical page", func(p *Pair) { p.Source.CurrentVersion = false }, "text", biz.CodeConflict},
		{"foreign target", func(p *Pair) { p.TargetProjectID = 2595706941 }, "text", biz.CodeInvalid},
		{"oversize bytes", func(*Pair) {}, strings.Repeat("日", 33334), biz.CodeInvalid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pair := base
			tc.change(&pair)
			_, err := pair.Save(biz.Actor{ID: int64(358608495)}, tc.content)
			var failure *biz.Error
			if !errors.As(err, &failure) || failure.Code != tc.code {
				t.Fatalf("want %s, got %v", tc.code, err)
			}
		})
	}
}
