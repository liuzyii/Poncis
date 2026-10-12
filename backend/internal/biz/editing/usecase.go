package editing

import (
	"context"
	"errors"

	"poncis/backend/internal/biz"
)

type SaveTranslationCommand struct {
	SourceID int64
	TargetID int64
	Content  string
}

type EditTranslationCommand struct {
	ID      int64
	Content string
}

// SaveCurrent applies the same shared current-text rules to human and admitted model writes.
func SaveCurrent(ctx context.Context, w CurrentWriter, actor biz.Actor, pair Pair, content string) (Translation, error) {
	next, err := pair.Save(actor, content)
	if err != nil {
		return Translation{}, err
	}
	return w.Store(ctx, next)
}

// Service is constructed once with its required repository. Its zero value is not usable.
type Service struct {
	repository Repository
}

func NewService(repository Repository) (*Service, error) {
	if repository == nil {
		return nil, errors.New("editing service requires a repository")
	}
	return &Service{repository: repository}, nil
}

func (s *Service) SaveTranslation(ctx context.Context, actor biz.Actor, in SaveTranslationCommand) (Translation, error) {
	return s.save(ctx, actor, in.Content, func(w Writer) (Pair, error) {
		return w.LoadForSource(ctx, in.SourceID, in.TargetID)
	})
}

func (s *Service) EditTranslation(ctx context.Context, actor biz.Actor, in EditTranslationCommand) (Translation, error) {
	return s.save(ctx, actor, in.Content, func(w Writer) (Pair, error) {
		return w.LoadForTranslation(ctx, in.ID)
	})
}

// save shares the actual save workflow; load selects the identity lookup for each entry, and the
// shared command applies the current-text rules to the loaded pair.
func (s *Service) save(ctx context.Context, actor biz.Actor, content string, load func(Writer) (Pair, error)) (Translation, error) {
	var stored Translation
	err := s.repository.Within(ctx, actor.ID, func(w Writer) error {
		pair, err := load(w)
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
