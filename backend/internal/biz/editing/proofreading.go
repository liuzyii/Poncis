package editing

import (
	"context"
	"strings"

	"poncis/backend/internal/biz"
)

type ProofreadCommand struct {
	ID              int64
	Selected        bool
	ExpectedVersion int64
}
type RestoreTranslationCommand struct {
	ID        int64
	HistoryID int64
}

// Proofread validates the current text; persistence supplies the confirmation timestamp.
func (p Pair) Proofread(actor biz.Actor, selected bool, expected int64) (Translation, error) {
	if !p.Exists {
		return Translation{}, &biz.Error{Code: biz.CodeNotFound, Message: "Translation not found"}
	}
	if err := p.Source.Writable(); err != nil {
		return Translation{}, err
	}
	if expected < 1 {
		return Translation{}, &biz.Error{Code: biz.CodeInvalid, Message: "expected_version required"}
	}
	if expected != p.Current.Version {
		return Translation{}, &biz.Error{Code: biz.CodeConflict, Message: "Translation version changed"}
	}
	next := p.Current
	if !selected {
		// Withdrawing a confirmation clears the byline and its time; the text itself stays.
		return next.WithoutProofreading(), nil
	}
	if strings.TrimSpace(next.Content) == "" || next.SourceTextVersion != p.Source.TextVersion {
		return Translation{}, &biz.Error{Code: biz.CodeConflict, Message: "Translation is empty or refers to older source text"}
	}
	next.Selected = true
	next.SelectorID = new(actor.ID)
	// The database stamps the confirmation time; the stored value is reported back.
	next.SelectedAt = nil
	return next, nil
}

// Proofread confirms or withdraws the proofreading mark of one shared translation.
func (s *Service) Proofread(ctx context.Context, actor biz.Actor, in ProofreadCommand) (Translation, error) {
	var stored Translation
	err := s.repository.Within(ctx, actor.ID, func(w Writer) error {
		pair, err := w.LoadForTranslation(ctx, in.ID)
		if err != nil {
			return err
		}
		next, err := pair.Proofread(actor, in.Selected, in.ExpectedVersion)
		if err != nil {
			return err
		}
		stored, err = w.StoreProofreading(ctx, next)
		return err
	})
	if err != nil {
		return Translation{}, err
	}
	return stored, nil
}

// RestoreTranslation brings one historical revision back as the shared current text. It is a
// human last-write-wins save, so the row keeps its identity and first contributor.
func (s *Service) RestoreTranslation(ctx context.Context, actor biz.Actor, in RestoreTranslationCommand) (Translation, error) {
	var stored Translation
	err := s.repository.Within(ctx, actor.ID, func(w Writer) error {
		pair, err := w.LoadForTranslation(ctx, in.ID)
		if err != nil {
			return err
		}
		content, err := w.HistoryContent(ctx, in.ID, in.HistoryID)
		if err != nil {
			return err
		}
		stored, err = SaveCurrent(ctx, w, actor, pair, content)
		return err
	})
	if err != nil {
		return Translation{}, err
	}
	return stored, nil
}
