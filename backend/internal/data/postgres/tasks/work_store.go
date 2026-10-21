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

// Store persists groups and their complete tasks. Shared execution
// lifecycle writes stay in the task metadata helpers. It never interprets workflow
// fields and never writes results or assets.
type Store struct{ db postgres.DBTX }

func NewStore(db postgres.DBTX) *Store { return &Store{db: db} }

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

// admit inserts complete tasks after their group. No unbound execution row can exist.
func (s *Store) admit(ctx context.Context, value tasks.Admission, displayNames []string) (int64, []tasks.Metadata, error) {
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
		Columns(columns...).Values(values...).Returning(entworkrun.FieldID, entworkrun.FieldCreatedAt)
	row, err := postgres.EntOne[struct {
		ID        int64 `db:"id"`
		CreatedAt int64 `db:"created_at"`
	}](ctx, s.db, insert)
	if err != nil {
		return 0, nil, err
	}
	runID, queuedAt := row.ID, row.CreatedAt
	receipts := make([]tasks.Metadata, 0, len(value.Drafts))
	for ordinal, draft := range value.Drafts {
		status := tasks.StatusQueued
		var finishedAt any
		if draft.SkipReason != "" {
			status, finishedAt = tasks.StatusSucceeded, queuedAt
		}
		insert := entsql.Dialect(dialect.Postgres).Insert(enttask.Table).
			Columns(enttask.FieldRunID, enttask.FieldOrdinal, enttask.FieldProjectID, enttask.FieldPageID,
				enttask.FieldDisplayName, enttask.FieldStatus, enttask.FieldSkipReason, enttask.FieldQueuedAt, enttask.FieldFinishedAt).
			Values(runID, ordinal, draft.ProjectID, nullableID(draft.PageID), displayNames[ordinal], status, nullableString(draft.SkipReason), queuedAt, finishedAt).
			Returning(metadataColumns...)
		row, err := postgres.EntOne[taskMetadataRow](ctx, s.db, insert)
		if err != nil {
			return 0, nil, err
		}
		metadata := taskMetadataValue(row)
		metadata.Kind, metadata.ProjectID, metadata.InitiatedBy, metadata.RetryCount = value.Kind, draft.ProjectID, value.ActorID, value.RetryCount
		receipts = append(receipts, metadata)
	}
	return runID, receipts, nil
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
