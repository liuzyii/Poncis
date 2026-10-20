package editing

import (
	"context"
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
	patch := in.Patch
	requested := patch.Order
	patch.Order = nil
	next, err := page.Apply(patch)
	if err != nil {
		return Source{}, err
	}
	var layout []Source
	if requested != nil {
		current, err := w.PageSources(ctx, page.Source.PageID)
		if err != nil {
			return Source{}, err
		}
		layout, err = ArrangeSources(current, map[int64]int64{in.ID: *requested})
		if err != nil {
			return Source{}, err
		}
	}
	stored, err := w.StoreSource(ctx, next)
	if err != nil {
		return Source{}, err
	}
	if requested != nil {
		if err = w.SetSourceOrder(ctx, page.Source.PageID, sourceIDs(layout)); err != nil {
			return Source{}, err
		}
		stored.Order = *requested
	}
	return stored, nil
}
