package editing

import (
	"context"
	"errors"

	"poncis/backend/internal/biz"
)

type RestoreTranslationCommand struct {
	SourceID int64
	RecordID int64
}

// SaveCurrent appends one saved text record under the same shared rules for human and admitted
// model writes. The previous record is never rewritten.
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

// RestoreTranslation appends the content of one saved record as the newest saved text of the same
// source. The record must belong to that source, and the appended record carries the author and
// time of this operation.
func (s *Service) RestoreTranslation(ctx context.Context, actor biz.Actor, in RestoreTranslationCommand) (Translation, error) {
	if in.SourceID <= 0 || in.RecordID <= 0 {
		return Translation{}, &biz.Error{Code: biz.CodeInvalid, Message: "source id and record id are required"}
	}
	var stored Translation
	err := s.repository.Within(ctx, actor.ID, func(w Writer) error {
		record, err := w.TranslationRecord(ctx, in.SourceID, in.RecordID)
		if err != nil {
			return err
		}
		pair, err := w.LoadForSource(ctx, in.SourceID)
		if err != nil {
			return err
		}
		if err = pair.Source.Writable(); err != nil {
			return err
		}
		stored, err = SaveCurrent(ctx, w, actor, pair, record.Content)
		return err
	})
	if err != nil {
		return Translation{}, err
	}
	return stored, nil
}
