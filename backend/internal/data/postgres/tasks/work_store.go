package tasks

import (
	"context"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"

	"poncis/backend/internal/biz/tasks"
	"poncis/backend/internal/data/postgres"
	entexportrun "poncis/backend/internal/data/postgres/ent/exportrun"
	enttask "poncis/backend/internal/data/postgres/ent/task"
	entworkrun "poncis/backend/internal/data/postgres/ent/workrun"
)

// Store persists business runs and their frozen target bindings. Shared execution
// lifecycle writes stay in the task metadata helpers. It never interprets workflow
// fields and never writes results or assets.
type Store struct{ db postgres.DBTX }

func NewStore(db postgres.DBTX) *Store { return &Store{db: db} }

func (s *Store) CreateRun(ctx context.Context, value tasks.Record) (int64, error) {
	if value.Kind == "" || value.Scope == "" || value.ProjectSetID <= 0 || value.ActorID <= 0 {
		return 0, postgres.ErrInvalid("Invalid work run")
	}
	columns := []string{entworkrun.FieldKind, entworkrun.FieldScope, entworkrun.FieldProjectSetID,
		entworkrun.FieldInitiatedBy, entworkrun.FieldRetryCount}
	values := []any{value.Kind, value.Scope, value.ProjectSetID, value.ActorID, value.RetryCount}
	if value.ProjectID > 0 {
		columns = append(columns, entworkrun.FieldProjectID)
		values = append(values, value.ProjectID)
	}
	if value.PageID > 0 {
		columns = append(columns, entworkrun.FieldPageID)
		values = append(values, value.PageID)
	}
	insert := entsql.Dialect(dialect.Postgres).Insert(entworkrun.Table).
		Columns(columns...).Values(values...).Returning(entworkrun.FieldID)
	row, err := postgres.EntOne[struct {
		ID int64 `db:"id"`
	}](ctx, s.db, insert)
	return row.ID, err
}

func (s *Store) CreateExportDetail(ctx context.Context, runID int64, mode, format, outputPath string, artifactID int64) error {
	columns := []string{entexportrun.FieldID, entexportrun.FieldMode, entexportrun.FieldFormat, entexportrun.FieldOutputPath}
	values := []any{runID, mode, format, outputPath}
	if artifactID > 0 {
		columns = append(columns, entexportrun.FieldArtifactAssetID)
		values = append(values, artifactID)
	}
	insert := entsql.Dialect(dialect.Postgres).Insert(entexportrun.Table).Columns(columns...).Values(values...)
	_, err := postgres.EntExec(ctx, s.db, insert)
	return err
}

// BindTask freezes the group and target together on one newly admitted task.
func (s *Store) BindTask(ctx context.Context, runID int64, ordinal int, target tasks.Target, skipReason string) error {
	if runID <= 0 || target.TaskID <= 0 || target.ProjectID <= 0 || ordinal < 0 {
		return postgres.ErrInvalid("Invalid task binding")
	}
	update := entsql.Dialect(dialect.Postgres).Update(enttask.Table).
		Set(enttask.FieldRunID, runID).
		Set(enttask.FieldOrdinal, ordinal).
		Set(enttask.FieldProjectID, target.ProjectID).
		Set(enttask.FieldPageID, nullableID(target.PageID)).
		Set(enttask.FieldDisplayName, target.Name).
		Set(enttask.FieldSkipReason, nullableString(skipReason)).
		Where(entsql.And(entsql.EQ(enttask.FieldID, target.TaskID), entsql.IsNull(enttask.FieldRunID)))
	changed, err := postgres.EntExec(ctx, s.db, update)
	if err != nil {
		return err
	}
	if changed.RowsAffected() != 1 {
		return postgres.ErrInvalid("Task is missing or already belongs to a group")
	}
	return nil
}

func nullableID(value int64) any {
	if value <= 0 {
		return nil
	}
	return value
}

func nullableString(value string) any {
	if value == "" {
		return nil
	}
	return value
}
