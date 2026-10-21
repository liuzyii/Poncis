package editing

import (
	"context"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/editing"
	"poncis/backend/internal/data/postgres"
	entmodel "poncis/backend/internal/data/postgres/ent"
	"poncis/backend/internal/data/postgres/ent/source"
	"poncis/backend/internal/data/postgres/ent/sourcedetail"
)

// LoadSource locks one original text line and reports the page facts a patch needs. The row lock
// stays on the physical table; the read-only detail projection supplies derived ownership.
func (w *editingWriter) LoadSource(ctx context.Context, id int64) (editing.SourcePage, error) {
	row, state, err := w.lockSourcePage(ctx, id)
	if err != nil {
		return editing.SourcePage{}, err
	}
	detail, err := postgres.ORM(w.tx).SourceDetail.Query().Where(sourcedetail.IDEQ(row.ID)).Only(ctx)
	if err != nil {
		return editing.SourcePage{}, err
	}
	values := []editing.Source{sourceValue(detail)}
	if err := attachCurrentTexts(ctx, w.tx, values); err != nil {
		return editing.SourcePage{}, err
	}
	return editing.SourcePage{
		Source:          values[0],
		Kind:            state.Page.Kind,
		ProjectArchived: state.ProjectArchived,
	}, nil
}

// StoreSource writes accepted attributes without moving any other entry. Page ordering is
// settled separately through SetSourceOrder in the same transaction.
func (w *editingWriter) StoreSource(ctx context.Context, value editing.Source) (editing.Source, error) {
	client := postgres.ORM(w.tx)
	update := client.Source.UpdateOneID(value.ID).
		SetRaw(value.Raw).
		SetOrder(value.Order)
	// A marker is either fully written or explicitly cleared; SetNillable would silently keep the
	// previous value, which is not the same as removing it.
	if value.X != nil {
		update = update.SetX(*value.X)
	} else {
		update = update.ClearX()
	}
	if value.Y != nil {
		update = update.SetY(*value.Y)
	} else {
		update = update.ClearY()
	}
	if value.PositionType != nil {
		update = update.SetPositionType(*value.PositionType)
	} else {
		update = update.ClearPositionType()
	}
	if _, err := update.Save(ctx); err != nil {
		return editing.Source{}, err
	}
	detail, err := client.SourceDetail.Query().Where(sourcedetail.IDEQ(value.ID)).Only(ctx)
	if err != nil {
		return editing.Source{}, err
	}
	stored := sourceValue(detail)
	if err = postgres.NotifyEdit(ctx, w.tx, w.actorID, stored.ProjectID, stored.ID, "page"); err != nil {
		return editing.Source{}, err
	}
	return stored, nil
}

// DeleteSource removes one original line. Saved texts, notes and reading records follow the
// database cascade in this same transaction. The document command settles the remaining page
// order and publishes its notification before committing.
func (w *editingWriter) DeleteSource(ctx context.Context, value editing.Source) error {
	if err := postgres.ORM(w.tx).Source.DeleteOneID(value.ID).Exec(ctx); err != nil {
		return err
	}
	return nil
}

// SetSourceOrder persists one final layout. The page lock and deferred unique constraint keep
// all changed positions atomic; rows whose order is already correct are left untouched.
func (w *editingWriter) SetSourceOrder(ctx context.Context, pageID int64, ids []int64) error {
	client := postgres.ORM(w.tx)
	rows, err := client.Source.Query().Where(source.PageIDEQ(pageID)).Select(source.FieldID, source.FieldOrder).All(ctx)
	if err != nil {
		return err
	}
	if len(rows) != len(ids) {
		return &biz.Error{Code: biz.CodeInvalid, Message: "Page source set changed"}
	}
	current := make(map[int64]int64, len(rows))
	for _, row := range rows {
		current[row.ID] = row.Order
	}
	seen := make(map[int64]bool, len(ids))
	for _, id := range ids {
		if _, ok := current[id]; !ok || seen[id] {
			return &biz.Error{Code: biz.CodeInvalid, Message: "Invalid page source order"}
		}
		seen[id] = true
	}
	changed := false
	for i, id := range ids {
		position := int64(i + 1)
		if current[id] == position {
			continue
		}
		if err := client.Source.Update().Where(source.IDEQ(id), source.PageIDEQ(pageID)).SetOrder(position).Exec(ctx); err != nil {
			return err
		}
		changed = true
	}
	if !changed {
		return nil
	}
	state, err := w.LockPage(ctx, pageID)
	if err != nil {
		return err
	}
	return postgres.NotifyEdit(ctx, w.tx, w.actorID, state.Page.ProjectID, pageID, "page")
}

// sourceValue projects the read-only detail view into the business value. Ownership and the
// derived requirement come from the view, never from client input or a second stored copy.
func sourceValue(row *entmodel.SourceDetail) editing.Source {
	return editing.Source{
		ID:           row.ID,
		ProjectID:    row.ProjectID,
		PageID:       row.PageID,
		Order:        row.Order,
		Raw:          row.Raw,
		X:            row.X,
		Y:            row.Y,
		PositionType: row.PositionType,
		Requirement:  row.Requirement,
	}
}
