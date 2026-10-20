package data

import (
	"context"
	"errors"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"

	"poncis/backend/internal/biz/tasks"
	entanalysisrun "poncis/backend/internal/data/ent/analysisrun"
	entexportrun "poncis/backend/internal/data/ent/exportrun"
	enttask "poncis/backend/internal/data/ent/task"
	enttaskitem "poncis/backend/internal/data/ent/taskitem"
	entworkrun "poncis/backend/internal/data/ent/workrun"
	"poncis/backend/internal/data/postgres"
)

// workStore is the single persistence boundary for the business run, its
// execution tasks and their frozen target items. It never interprets workflow
// fields and never writes results or assets.
type workStore struct{ db postgres.DBTX }

func newWorkStore(db postgres.DBTX) *workStore { return &workStore{db: db} }

func (s *workStore) createRun(ctx context.Context, value tasks.WorkRun) (tasks.WorkRun, error) {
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

func (s *workStore) createAnalysisDetail(ctx context.Context, runID int64, mode string) error {
	insert := entsql.Dialect(dialect.Postgres).Insert(entanalysisrun.Table).
		Columns(entanalysisrun.FieldID, entanalysisrun.FieldMode).Values(runID, mode)
	_, err := postgres.EntExec(ctx, s.db, insert)
	return err
}

func (s *workStore) createExportDetail(ctx context.Context, runID int64, mode, format, outputPath string, artifactID int64) error {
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

func (s *workStore) attachTask(ctx context.Context, taskID, runID int64) error {
	if taskID <= 0 || runID <= 0 {
		return postgres.ErrInvalid("Invalid task attachment")
	}
	_, err := postgres.ORM(s.db).Task.Update().Where(enttask.IDEQ(taskID)).
		SetRunID(runID).Save(ctx)
	return err
}

func (s *workStore) createTask(ctx context.Context, runID int64) (tasks.ExecutionTask, error) {
	if runID <= 0 {
		return tasks.ExecutionTask{}, postgres.ErrInvalid("Invalid execution task")
	}
	insert := entsql.Dialect(dialect.Postgres).Insert(enttask.Table).
		Columns(enttask.FieldRunID).
		Values(runID).
		Returning(enttask.FieldID, enttask.FieldRunID,
			enttask.FieldStatus, enttask.FieldQueuedAt, enttask.FieldStartedAt, enttask.FieldFinishedAt)
	return s.insertedTask(ctx, insert)
}

func (s *workStore) createItem(ctx context.Context, value tasks.TaskItem) (tasks.TaskItem, error) {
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

func (s *workStore) insertedTask(ctx context.Context, insert *entsql.InsertBuilder) (tasks.ExecutionTask, error) {
	row, err := postgres.EntOne[struct {
		ID         int64  `db:"id"`
		RunID      *int64 `db:"run_id"`
		Status     string `db:"status"`
		QueuedAt   int64  `db:"queued_at"`
		StartedAt  *int64 `db:"started_at"`
		FinishedAt *int64 `db:"finished_at"`
	}](ctx, s.db, insert)
	if err != nil {
		return tasks.ExecutionTask{}, err
	}
	return executionTaskValue(row), nil
}

func executionTaskValue(row struct {
	ID         int64  `db:"id"`
	RunID      *int64 `db:"run_id"`
	Status     string `db:"status"`
	QueuedAt   int64  `db:"queued_at"`
	StartedAt  *int64 `db:"started_at"`
	FinishedAt *int64 `db:"finished_at"`
}) tasks.ExecutionTask {
	value := tasks.ExecutionTask{ID: row.ID, Status: row.Status,
		QueuedAt: postgres.Time(row.QueuedAt), StartedAt: postgres.TimePointer(row.StartedAt),
		FinishedAt: postgres.TimePointer(row.FinishedAt)}
	if row.RunID != nil {
		value.RunID = *row.RunID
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

func (s *workStore) run(ctx context.Context, id int64) (tasks.WorkRun, error) {
	row, err := postgres.ORM(s.db).WorkRun.Query().Where(entworkrun.IDEQ(id)).Only(ctx)
	if err != nil {
		return tasks.WorkRun{}, err
	}
	return tasks.WorkRun{ID: row.ID, Kind: row.Kind, Scope: row.Scope, ProjectSetID: row.ProjectSetID,
		ProjectID: derefInt64(row.ProjectID), PageID: derefInt64(row.PageID), InitiatedBy: row.InitiatedBy, RetryCount: row.RetryCount,
		Cancelled: row.Cancelled, CreatedAt: postgres.Time(row.CreatedAt)}, nil
}

func (s *workStore) task(ctx context.Context, id int64) (tasks.ExecutionTask, error) {
	row, err := postgres.ORM(s.db).Task.Query().Where(enttask.IDEQ(id)).Only(ctx)
	if err != nil {
		return tasks.ExecutionTask{}, err
	}
	return tasks.ExecutionTask{ID: row.ID, RunID: derefInt64(row.RunID), Status: row.Status, QueuedAt: postgres.Time(row.QueuedAt),
		StartedAt: postgres.TimePointer(row.StartedAt), FinishedAt: postgres.TimePointer(row.FinishedAt)}, nil
}

func (s *workStore) items(ctx context.Context, taskID int64) ([]tasks.TaskItem, error) {
	rows, err := postgres.ORM(s.db).TaskItem.Query().Where(enttaskitem.TaskIDEQ(taskID)).
		Order(enttaskitem.ByOrdinal()).All(ctx)
	if err != nil {
		return nil, err
	}
	items := make([]tasks.TaskItem, 0, len(rows))
	for _, row := range rows {
		items = append(items, tasks.TaskItem{ID: row.ID, RunID: row.RunID, TaskID: row.TaskID, Ordinal: row.Ordinal,
			ProjectID: row.ProjectID, PageID: derefInt64(row.PageID), DisplayName: row.DisplayName,
			SkipReason: derefString(row.SkipReason)})
	}
	return items, nil
}

// claimTask moves exactly one queued task to running. A River redelivery or a
// concurrent worker gets claimed=false and must not start a second terminal.
func (s *workStore) claimTask(ctx context.Context, taskID int64) (tasks.ExecutionTask, bool, error) {
	update := entsql.Dialect(dialect.Postgres).Update(enttask.Table).
		Set(enttask.FieldStatus, tasks.StatusRunning).
		Where(entsql.And(entsql.EQ(enttask.FieldID, taskID), entsql.EQ(enttask.FieldStatus, tasks.StatusQueued))).
		Returning(enttask.FieldID, enttask.FieldRunID,
			enttask.FieldStatus, enttask.FieldQueuedAt, enttask.FieldStartedAt, enttask.FieldFinishedAt)
	taskStarted(update)
	row, err := postgres.EntOne[struct {
		ID         int64  `db:"id"`
		RunID      *int64 `db:"run_id"`
		Status     string `db:"status"`
		QueuedAt   int64  `db:"queued_at"`
		StartedAt  *int64 `db:"started_at"`
		FinishedAt *int64 `db:"finished_at"`
	}](ctx, s.db, update)
	if err != nil {
		if postgres.NoRows(err) {
			return tasks.ExecutionTask{}, false, nil
		}
		return tasks.ExecutionTask{}, false, err
	}
	return executionTaskValue(row), true, nil
}

func (s *workStore) finishTask(ctx context.Context, taskID int64, status string) (bool, error) {
	if status != tasks.StatusSucceeded && status != tasks.StatusFailed && status != tasks.StatusCancelled {
		return false, errors.New("invalid terminal task status")
	}
	update := entsql.Dialect(dialect.Postgres).Update(enttask.Table).
		Set(enttask.FieldStatus, status).
		Where(entsql.And(entsql.EQ(enttask.FieldID, taskID),
			entsql.In(enttask.FieldStatus, tasks.StatusQueued, tasks.StatusRunning)))
	taskFinished(update)
	tag, err := postgres.EntExec(ctx, s.db, update)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

func derefInt64(value *int64) int64 {
	if value == nil {
		return 0
	}
	return *value
}

func derefString(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}
