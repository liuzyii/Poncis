package editing

import (
	"context"
	"errors"
	"poncis/backend/internal/biz"
	"testing"
	"time"
)

func proofreadPair() Pair {
	return Pair{Source: SourceState{ProjectID: 4106060478, TextVersion: 2, CurrentVersion: true}, TargetProjectID: 4106060478, Exists: true, Current: Translation{ID: 3647323098, Content: "正文", SourceTextVersion: 2, Version: 5, ContributorID: 1216469057, UpdatedBy: pointer(int64(1211052853))}}
}
func TestProofreadingDoesNotBecomeAnotherTranslation(t *testing.T) {
	p := proofreadPair()
	confirmed, err := p.Proofread(biz.Actor{ID: 829999642}, true, 5)
	if err != nil || !confirmed.Selected || confirmed.SelectorID == nil || *confirmed.SelectorID != 829999642 || confirmed.ContributorID != 1216469057 || *confirmed.UpdatedBy != 1211052853 || confirmed.Content != p.Current.Content || confirmed.Version != 5 {
		t.Fatalf("proofreading changed translation identity: %+v %v", confirmed, err)
	}
	now := time.Now()
	p.Current = confirmed
	p.Current.SelectedAt = &now
	cancelled, err := p.Proofread(biz.Actor{ID: int64(3363671541)}, false, 5)
	if err != nil || cancelled.Selected || cancelled.SelectorID != nil || cancelled.SelectedAt != nil || p.Current.SelectorID == nil {
		t.Fatal("cancel did not clear proofreading or mutated original")
	}
}
func TestProofreadingRejectsMissingStaleAndUnavailableText(t *testing.T) {
	cases := []struct {
		name     string
		prepare  func(*Pair)
		version  int64
		selected bool
		code     biz.Code
	}{
		{"missing", func(p *Pair) { p.Exists = false }, 5, true, biz.CodeNotFound},
		{"stale current", nil, 4, true, biz.CodeConflict},
		{"missing version", nil, 0, true, biz.CodeInvalid},
		{"empty", func(p *Pair) { p.Current.Content = "" }, 5, true, biz.CodeConflict},
		{"whitespace only", func(p *Pair) { p.Current.Content = " \t\n\u3000" }, 5, true, biz.CodeConflict},
		{"stale original", func(p *Pair) { p.Source.TextVersion = 3 }, 5, true, biz.CodeConflict},
		{"archived original", func(p *Pair) { p.Source.Archived = true }, 5, false, biz.CodeConflict},
		{"archived page", func(p *Pair) { p.Source.FileArchived = true }, 5, true, biz.CodeConflict},
		{"historical page", func(p *Pair) { p.Source.CurrentVersion = false }, 5, true, biz.CodeConflict},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := proofreadPair()
			if tc.prepare != nil {
				tc.prepare(&p)
			}
			_, err := p.Proofread(biz.Actor{ID: 829999642}, tc.selected, tc.version)
			var failure *biz.Error
			if !errors.As(err, &failure) || failure.Code != tc.code {
				t.Fatalf("want %s got %v", tc.code, err)
			}
		})
	}
}
func TestRestoreUsesSharedHumanSaveAndCommit(t *testing.T) {
	repo := &memoryRepository{pair: proofreadPair()}
	repo.pair.Current.Selected = true
	repo.pair.Current.SelectorID = pointer(int64(829999642))
	service, err := NewService(repo)
	if err != nil {
		t.Fatal(err)
	}
	restored, err := service.RestoreTranslation(context.Background(), biz.Actor{ID: int64(1144055193)}, RestoreTranslationCommand{ID: int64(3647323098), HistoryID: int64(1248952799)})
	if err != nil || restored.ID != 3647323098 || restored.Content != "historical text" || restored.ContributorID != 1216469057 || restored.Version != 6 || restored.Selected || restored.UpdatedBy == nil || *restored.UpdatedBy != 1144055193 {
		t.Fatalf("restore created another row or kept stale confirmation: %+v %v", restored, err)
	}
	repo.failure = errors.New("commit unavailable")
	if _, err := service.Proofread(context.Background(), biz.Actor{ID: 829999642}, ProofreadCommand{ID: int64(3647323098), Selected: true, ExpectedVersion: 6}); !errors.Is(err, repo.failure) || repo.pair.Current.Selected {
		t.Fatal("failed confirmation leaked outside transaction")
	}
}
