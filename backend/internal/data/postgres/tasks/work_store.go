package tasks

import (
	"context"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"

	"poncis/backend/internal/biz/tasks"
	"poncis/backend/internal/data/postgres"
	entanalysisrun "poncis/backend/internal/data/postgres/ent/analysisrun"
	entexportrun "poncis/backend/internal/data/postgres/ent/exportrun"
	enttask "poncis/backend/internal/data/postgres/ent/task"
	enttaskitem "poncis/backend/internal/data/postgres/ent/taskitem"
	entworkrun "poncis/backend/internal/data/postgres/ent/workrun"
)

// Store persists business runs and their frozen target bindings. Shared execution
// lifecycle writes stay in the task metadata helpers. It never interprets workflow
// fields and never writes results or assets.
type Store struct{ db postgres.DBTX }

func NewStore(db postgres.DBTX) *Store { return &Store{db: db} }

func (s *Store) CreateRun(ctx context.Context, value tasks.WorkRun) (tasks.WorkRun, error) {
	if value.Kind == "" || value.Scope == "" || value.ProjectSetID <= 0 || value.InitiatedBy <= 0 {
		return tasks.WorkRun{}, postgres.ErrInvalid("Invalid work run")
	}
	columns := []string{entworkrun.FieldKind, entworkrun.FieldScope, entworkrun.FieldProjectSetID,
		entworkrun.FieldInitiatedBy, entworkrun.FieldRetryCount}
	values := []any{value.Kind, value.Scope, value.ProjectSetID, value.InitiatedBy, value.RetryCount}
	if value.ProjectID > 0 {
		columns = append(columns, entworkrun.FieldProjectID)
		values = append(values, value.ProjectID)
	}
	if value.PageID > 0 {
		columns = append(columns, entworkrun.FieldPageID)
		values = append(values, value.PageID)
	}
	insert := entsql.Dialect(dialect.Postgres).Insert(entworkrun.Table).
		Columns(columns...).Values(values...).Returning(entworkrun.Columns...)
	row, err := postgres.EntOne[struct {
		ID           int64  `db:"id"`
		Kind         string `db:"kind"`
		Scope        string `db:"scope"`
		ProjectSetID int64  `db:"project_set_id"`
		ProjectID    *int64 `db:"project_id"`
		PageID       *int64 `db:"page_id"`
		InitiatedBy  int64  `db:"initiated_by"`
		RetryCount   int    `db:"retry_count"`
		Cancelled    bool   `db:"cancelled"`
		CreatedAt    int64  `db:"created_at"`
	}](ctx, s.db, insert)
	if err != nil {
		return tasks.WorkRun{}, err
	}
	return workRunValue(row), nil
}

func workRunValue(row struct {
	ID           int64  `db:"id"`
	Kind         string `db:"kind"`
	Scope        string `db:"scope"`
	ProjectSetID int64  `db:"project_set_id"`
	ProjectID    *int64 `db:"project_id"`
	PageID       *int64 `db:"page_id"`
	InitiatedBy  int64  `db:"initiated_by"`
	RetryCount   int    `db:"retry_count"`
	Cancelled    bool   `db:"cancelled"`
	CreatedAt    int64  `db:"created_at"`
}) tasks.WorkRun {
	value := tasks.WorkRun{ID: row.ID, Kind: row.Kind, Scope: row.Scope, ProjectSetID: row.ProjectSetID,
		InitiatedBy: row.InitiatedBy, RetryCount: row.RetryCount, Cancelled: row.Cancelled, CreatedAt: postgres.Time(row.CreatedAt)}
	if row.ProjectID != nil {
		value.ProjectID = *row.ProjectID
	}
	if row.PageID != nil {
		value.PageID = *row.PageID
	}
	return value
}

func (s *Store) CreateAnalysisDetail(ctx context.Context, runID int64, mode string) error {
	insert := entsql.Dialect(dialect.Postgres).Insert(entanalysisrun.Table).
		Columns(entanalysisrun.FieldID, entanalysisrun.FieldMode).Values(runID, mode)
	_, err := postgres.EntExec(ctx, s.db, insert)
	return err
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

func (s *Store) AttachTask(ctx context.Context, taskID, runID int64) error {
	if taskID <= 0 || runID <= 0 {
		return postgres.ErrInvalid("Invalid task attachment")
	}
	_, err := postgres.ORM(s.db).Task.Update().Where(enttask.IDEQ(taskID)).
		SetRunID(runID).Save(ctx)
	return err
}

func (s *Store) CreateItem(ctx context.Context, value tasks.TaskItem) (tasks.TaskItem, error) {
	if value.RunID <= 0 || value.TaskID <= 0 || value.ProjectID <= 0 || value.Ordinal < 0 {
		return tasks.TaskItem{}, postgres.ErrInvalid("Invalid task item")
	}
	insert := entsql.Dialect(dialect.Postgres).Insert(enttaskitem.Table).
		Columns(enttaskitem.FieldRunID, enttaskitem.FieldTaskID, enttaskitem.FieldOrdinal, enttaskitem.FieldProjectID,
			enttaskitem.FieldPageID, enttaskitem.FieldDisplayName, enttaskitem.FieldSkipReason).
		Values(value.RunID, value.TaskID, value.Ordinal, value.ProjectID, nullableID(value.PageID), value.DisplayName,
			nullableString(value.SkipReason)).
		Returning(enttaskitem.Columns...)
	row, err := postgres.EntOne[struct {
		ID          int64   `db:"id"`
		RunID       int64   `db:"run_id"`
		TaskID      int64   `db:"task_id"`
		Ordinal     int     `db:"ordinal"`
		ProjectID   int64   `db:"project_id"`
		PageID      *int64  `db:"page_id"`
		DisplayName string  `db:"display_name"`
		SkipReason  *string `db:"skip_reason"`
	}](ctx, s.db, insert)
	if err != nil {
		return tasks.TaskItem{}, err
	}
	return taskItemValue(row), nil
}

func taskItemValue(row struct {
	ID          int64   `db:"id"`
	RunID       int64   `db:"run_id"`
	TaskID      int64   `db:"task_id"`
	Ordinal     int     `db:"ordinal"`
	ProjectID   int64   `db:"project_id"`
	PageID      *int64  `db:"page_id"`
	DisplayName string  `db:"display_name"`
	SkipReason  *string `db:"skip_reason"`
}) tasks.TaskItem {
	value := tasks.TaskItem{ID: row.ID, RunID: row.RunID, TaskID: row.TaskID,
		Ordinal: row.Ordinal, ProjectID: row.ProjectID, DisplayName: row.DisplayName}
	if row.PageID != nil {
		value.PageID = *row.PageID
	}
	if row.SkipReason != nil {
		value.SkipReason = *row.SkipReason
	}
	return value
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
