package editing

import (
	"context"

	"poncis/backend/internal/biz"
)

type EditSourceCommand struct {
	ID    int64
	Patch SourcePatch
}

// EditSource is the public business command shared by human requests and task submissions.
// The caller supplies a business-owned session; no database handle is accepted.
func EditSource(ctx context.Context, w SourceWriter, in EditSourceCommand) (Source, error) {
	page, err := w.LoadSource(ctx, in.ID)
	if err != nil {
		return Source{}, err
	}
	change, err := page.Apply(in.Patch)
	if err != nil {
		return Source{}, err
	}
	return w.StoreSource(ctx, change)
}

// EditSource runs the shared command inside one transaction that binds the signed-in identity.
func (s *Service) EditSource(ctx context.Context, actor biz.Actor, in EditSourceCommand) (Source, error) {
	var stored Source
	err := s.repository.Within(ctx, actor.ID, func(w Writer) error {
		value, err := EditSource(ctx, w, in)
		if err != nil {
			return err
		}
		stored = value
		return nil
	})
	if err != nil {
		return Source{}, err
	}
	return stored, nil
}
