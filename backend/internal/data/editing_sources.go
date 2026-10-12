package data

import (
	"context"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"

	"poncis/backend/internal/biz/editing"
	entmodel "poncis/backend/internal/data/ent"
	"poncis/backend/internal/data/ent/source"
	"poncis/backend/internal/data/ent/sourcehistory"
	"poncis/backend/internal/data/ent/translation"
	"poncis/backend/internal/data/postgres"
)

// LoadSource locks one original text line and reports the page facts a patch needs.
func (w *editingWriter) LoadSource(ctx context.Context, id int64) (editing.SourcePage, error) {
	row, page, err := w.lockSourcePage(ctx, id)
	if err != nil {
		return editing.SourcePage{}, err
	}
	return editing.SourcePage{
		Source:         sourceValue(row),
		Kind:           page.File.Kind,
		FileArchived:   page.File.Archived || page.AncestorsArchived,
		CurrentVersion: page.File.ActiveVersionID != nil && *page.File.ActiveVersionID == row.FileVersionID,
	}, nil
}

// StoreSource persists the accepted change with everything that must land with it: the row, its
// history, the page's structural version, the proofreading it invalidates, the compacted order of
// surviving lines, and the project notification.
func (w *editingWriter) StoreSource(ctx context.Context, change editing.SourceChange) (editing.Source, error) {
	client := postgres.ORM(w.tx)
	value := change.Value
	if change.OrderPosition != nil && !value.Archived {
		position, err := w.compactSources(ctx, value.FileVersionID, value.ID, change.OrderPosition)
		if err != nil {
			return editing.Source{}, err
		}
		value.OrderKey = position
	}
	update := client.Source.UpdateOneID(value.ID).
		SetContent(value.Content).
		SetOrderKey(value.OrderKey).
		SetRequirement(value.Requirement).
		SetArchived(value.Archived).
		SetTextVersion(value.TextVersion).
		AddVersion(1)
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
	if value.LineBreakAfter != nil {
		update = update.SetLineBreakAfter(*value.LineBreakAfter)
	} else {
		update = update.ClearLineBreakAfter()
	}
	row, err := update.Save(ctx)
	if err != nil {
		return editing.Source{}, err
	}
	stored := sourceValue(row)
	if change.Structural {
		if err = w.markSourceSet(ctx, stored.FileVersionID); err != nil {
			return editing.Source{}, err
		}
	}
	if err = w.recordSources(ctx, []editing.Source{stored}); err != nil {
		return editing.Source{}, err
	}
	if change.TextChanged {
		if err = w.invalidateProofreading(ctx, stored.ID); err != nil {
			return editing.Source{}, err
		}
	}
	if change.CompactOrder {
		if _, err = w.compactSources(ctx, stored.FileVersionID, 0, nil); err != nil {
			return editing.Source{}, err
		}
	}
	if err = postgres.Notify(ctx, w.tx, stored.ProjectID, stored.ID, "source"); err != nil {
		return editing.Source{}, err
	}
	return stored, nil
}

// markSourceSet advances the page's source-set version and clears its no-text flag while a
// required line survives. The two facts belong to one statement.
func (w *editingWriter) markSourceSet(ctx context.Context, versionID int64) error {
	client := postgres.ORM(w.tx)
	required, err := client.Source.Query().
		Where(source.FileVersionIDEQ(versionID), source.ArchivedEQ(false), source.RequirementEQ("required")).
		Exist(ctx)
	if err != nil {
		return err
	}
	update := client.FileVersion.UpdateOneID(versionID).AddSourceSetVersion(1)
	if required {
		update = update.SetNoText(false)
	}
	return update.Exec(ctx)
}

// recordSources appends one immutable revision per changed line; occurred_at is the database clock.
func (w *editingWriter) recordSources(ctx context.Context, rows []editing.Source) error {
	if len(rows) == 0 {
		return nil
	}
	insert := entsql.Dialect(dialect.Postgres).Insert(sourcehistory.Table).
		Columns(
			sourcehistory.FieldSourceID, sourcehistory.FieldContent,
			sourcehistory.FieldX, sourcehistory.FieldY, sourcehistory.FieldPositionType,
			sourcehistory.FieldLineBreakAfter, sourcehistory.FieldSourceVersion,
			sourcehistory.FieldEditorName, sourcehistory.FieldOccurredAt,
		)
	for _, row := range rows {
		insert.Values(row.ID, row.Content, row.X, row.Y, row.PositionType,
			row.LineBreakAfter, row.Version, w.editorName, entsql.Expr("now()"))
	}
	_, err := postgres.EntExec(ctx, w.tx, insert)
	return err
}

// compactSources preserves the reading order of the other live lines, optionally leaving one
// logical position for an inserted or moved line. Only changed positions receive a revision.
// The caller already holds the page lock and writes the inserted/moved line in this transaction.
func (w *editingWriter) compactSources(ctx context.Context, versionID, excludedID int64, requested *int64) (int64, error) {
	otherLines := entsql.And(
		entsql.EQ(source.FieldFileVersionID, versionID),
		entsql.EQ(source.FieldArchived, false),
		entsql.NEQ(source.FieldID, excludedID),
	)
	var position int64
	if requested != nil {
		position = *requested
		count, err := postgres.ORM(w.tx).Source.Query().Where(func(s *entsql.Selector) {
			s.Where(otherLines)
		}).Count(ctx)
		if err != nil {
			return 0, err
		}
		if position == 0 {
			position = int64(count) + 1
		}
		if position > int64(count)+1 {
			position = int64(count) + 1
		}
	}
	target := entsql.Table(source.Table)
	ranked := entsql.With("ranked", source.FieldID, "position")
	positions := postgres.EntSelect(source.Table, source.FieldID)
	positions.AppendSelectExprAs(entsql.ExprFunc(func(b *entsql.Builder) {
		b.WriteString("row_number() OVER (ORDER BY ")
		b.Ident(source.FieldOrderKey).WriteString(", ").Ident(source.FieldID).WriteString(")")
	}), "position")
	positions.Where(otherLines)
	rankedPosition := entsql.Dialect(dialect.Postgres).Select().From(entsql.Table(ranked.Name()))
	rankedPosition.AppendSelectExpr(entsql.ExprFunc(func(b *entsql.Builder) {
		b.Ident(ranked.C("position"))
		if position > 0 {
			b.WriteString(" + CASE WHEN ").Ident(ranked.C("position")).WriteString(" >= ").Arg(position)
			b.WriteString(" THEN 1 ELSE 0 END")
		}
	}))
	rankedPosition.Where(entsql.ColumnsEQ(ranked.C(source.FieldID), target.C(source.FieldID)))
	statement, args := entsql.Dialect(dialect.Postgres).
		Update(source.Table).
		Prefix(ranked.As(positions)).
		Set(source.FieldOrderKey, entsql.ExprFunc(func(b *entsql.Builder) {
			b.WriteByte('(').Join(rankedPosition).WriteByte(')')
		})).
		Add(source.FieldVersion, 1).
		Where(entsql.And(
			otherLines,
			entsql.P(func(b *entsql.Builder) {
				b.Ident(target.C(source.FieldOrderKey)).WriteString(" <> (")
				b.Join(rankedPosition).WriteByte(')')
			}),
		)).
		Returning(source.FieldID).
		Query()
	rows, err := w.tx.Query(ctx, statement, args...)
	if err != nil {
		return 0, err
	}
	moved := []int64{}
	for rows.Next() {
		var id int64
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		moved = append(moved, id)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return 0, err
	}
	if len(moved) == 0 {
		return position, nil
	}
	compacted, err := postgres.ORM(w.tx).Source.Query().
		Where(source.IDIn(moved...)).
		Order(source.ByOrderKey(), source.ByID()).
		All(ctx)
	if err != nil {
		return 0, err
	}
	values := make([]editing.Source, 0, len(compacted))
	for _, row := range compacted {
		values = append(values, sourceValue(row))
	}
	return position, w.recordSources(ctx, values)
}

// invalidateProofreading withdraws the confirmation of the translations of a changed line: text
// that no longer matches cannot stay approved.
func (w *editingWriter) invalidateProofreading(ctx context.Context, sourceID int64) error {
	client := postgres.ORM(w.tx)
	rows, err := client.Translation.Query().
		Where(translation.SourceIDEQ(sourceID), translation.SelectedEQ(true)).
		ForUpdate().
		All(ctx)
	if err != nil || len(rows) == 0 {
		return err
	}
	ids := make([]int64, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.ID)
	}
	if _, err = client.Translation.Update().
		Where(translation.IDIn(ids...)).
		SetSelected(false).
		ClearSelectorID().
		ClearSelectedAt().
		AddVersion(1).
		Save(ctx); err != nil {
		return err
	}
	after, err := client.Translation.Query().Where(translation.IDIn(ids...)).All(ctx)
	if err != nil {
		return err
	}
	for _, row := range after {
		if err = recordTranslation(ctx, w.tx, translationValue(row), w.editorName); err != nil {
			return err
		}
	}
	return nil
}

// sourceValue projects the storage row into the business value.
func sourceValue(row *entmodel.Source) editing.Source {
	return editing.Source{
		ID:             row.ID,
		ProjectID:      row.ProjectID,
		FileVersionID:  row.FileVersionID,
		OrderKey:       row.OrderKey,
		Content:        row.Content,
		X:              row.X,
		Y:              row.Y,
		PositionType:   row.PositionType,
		LineBreakAfter: row.LineBreakAfter,
		Requirement:    row.Requirement,
		Archived:       row.Archived,
		TextVersion:    row.TextVersion,
		Version:        row.Version,
	}
}
