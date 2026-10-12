package data

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"poncis/backend/internal/biz/automation"
	"poncis/backend/internal/biz/delivery"
	"poncis/backend/internal/biz/editing"
	entmodel "poncis/backend/internal/data/ent"
	"poncis/backend/internal/data/ent/analysistask"
	"poncis/backend/internal/data/ent/file"
	"poncis/backend/internal/data/ent/prefilltask"
	"poncis/backend/internal/data/postgres"
)

type AutomationRepository struct {
	db    *pgxpool.Pool
	queue *river.Client[pgx.Tx]
}

type automationWriter struct {
	*documentWriter
	queue *river.Client[pgx.Tx]
}

var _ automation.Repository = (*AutomationRepository)(nil)
var _ automation.TermExtractionRepository = (*AutomationRepository)(nil)

var _ automation.Writer = (*automationWriter)(nil)
var _ automation.ExtractionWriter = (*automationWriter)(nil)

// NewAutomationRepository owns the pool and the job queue the admitted work is enqueued on.
func NewAutomationRepository(db *pgxpool.Pool, queue *river.Client[pgx.Tx]) (*AutomationRepository, error) {
	if db == nil {
		return nil, errors.New("automation repository requires a database pool")
	}
	if queue == nil {
		return nil, errors.New("automation repository requires a job queue")
	}
	return &AutomationRepository{db: db, queue: queue}, nil
}

// taskValue projects one admitted task with its frozen input, stored response and applied item keys.
func taskValue(row *entmodel.PrefillTask) (automation.PrefillTask, error) {
	value := automation.PrefillTask{
		ID:            row.ID,
		ProjectID:     row.ProjectID,
		FileVersionID: row.FileVersionID,
		TargetID:      row.TargetID,
		InitiatedBy:   row.InitiatedBy,
		Status:        row.Status,
		FilledCount:   row.FilledCount,
		SkippedCount:  row.SkippedCount,
		RequestKey:    row.RequestKey,
		Attempt:       row.Attempt,
		Error:         row.Error,
		CreatedAt:     row.CreatedAt,
	}
	if len(row.InputJSON) > 0 {
		input, err := decodePrefillInput(row.InputJSON)
		if err != nil {
			return automation.PrefillTask{}, err
		}
		value.Input = input
	}
	if len(row.ResultJSON) > 0 {
		result := automation.ModelResult{}
		if err := json.Unmarshal(row.ResultJSON, &result); err != nil {
			return automation.PrefillTask{}, err
		}
		value.Result = &result
	}
	if len(row.AppliedItems) > 0 {
		var applied map[string]jsonID
		if err := json.Unmarshal(row.AppliedItems, &applied); err != nil {
			return automation.PrefillTask{}, err
		}
		value.Applied = make(map[string]int64, len(applied))
		for key, id := range applied {
			value.Applied[key] = int64(id)
		}
	}
	if len(row.ModelRequestMetadata) > 0 {
		metadata := automation.ModelMetadata{}
		if err := json.Unmarshal(row.ModelRequestMetadata, &metadata); err != nil {
			return automation.PrefillTask{}, err
		}
		value.Metadata = &metadata
	}
	return value, nil
}

// analysisValue projects one analysis task with its frozen snapshot and stored response.
func analysisValue(row *entmodel.AnalysisTask) (automation.AnalysisTask, error) {
	value := automation.AnalysisTask{
		ID:            row.ID,
		ProjectID:     row.ProjectID,
		FileID:        row.FileID,
		FileVersionID: row.FileVersionID,
		InitiatedBy:   row.InitiatedBy,
		Status:        row.Status,
		FilledCount:   row.FilledCount,
		SkippedCount:  row.SkippedCount,
		Error:         row.Error,
		CreatedAt:     row.CreatedAt,
	}
	if len(row.Arguments) > 0 {
		if err := json.Unmarshal(row.Arguments, &value.Arguments); err != nil {
			return automation.AnalysisTask{}, err
		}
	}
	if len(row.InputJSON) > 0 {
		snapshot, err := decodeAnalysisSnapshot(row.InputJSON)
		if err != nil {
			return automation.AnalysisTask{}, err
		}
		value.Snapshot = snapshot
	}
	if len(row.ResultJSON) > 0 {
		result := automation.ModelResult{}
		if err := json.Unmarshal(row.ResultJSON, &result); err != nil {
			return automation.AnalysisTask{}, err
		}
		value.Result = &result
	}
	if len(row.AppliedItems) > 0 {
		var applied map[string]jsonID
		if err := json.Unmarshal(row.AppliedItems, &applied); err != nil {
			return automation.AnalysisTask{}, err
		}
		value.Applied = make(map[string]int64, len(applied))
		for key, id := range applied {
			value.Applied[key] = int64(id)
		}
	}
	if len(row.ModelRequestMetadata) > 0 {
		metadata := automation.ModelMetadata{}
		if err := json.Unmarshal(row.ModelRequestMetadata, &metadata); err != nil {
			return automation.AnalysisTask{}, err
		}
		value.Metadata = &metadata
	}
	return value, nil
}

// Asset reads one asset for a task's own state check.
func (r *AutomationRepository) Asset(ctx context.Context, id int64) (delivery.Asset, error) {
	value, err := readAsset(ctx, r.db, id)
	return value, storageError(err)
}

// File reads one node of the editing tree.
func (r *AutomationRepository) File(ctx context.Context, id int64) (editing.File, error) {
	row, err := postgres.ORM(r.db).File.Query().Where(file.IDEQ(id)).Only(ctx)
	if err != nil {
		return editing.File{}, storageError(err)
	}
	return fileValue(row), nil
}

// Task reads one admitted task.
func (r *AutomationRepository) Task(ctx context.Context, id int64) (automation.PrefillTask, error) {
	row, err := postgres.ORM(r.db).PrefillTask.Query().Where(prefilltask.IDEQ(id)).Only(ctx)
	if err != nil {
		return automation.PrefillTask{}, storageError(err)
	}
	value, err := taskValue(row)
	return value, storageError(err)
}

// Analysis reads one analysis task.
func (r *AutomationRepository) Analysis(ctx context.Context, id int64) (automation.AnalysisTask, error) {
	row, err := postgres.ORM(r.db).AnalysisTask.Query().Where(analysistask.IDEQ(id)).Only(ctx)
	if err != nil {
		return automation.AnalysisTask{}, storageError(err)
	}
	value, err := analysisValue(row)
	return value, storageError(err)
}

// Within owns one automation transaction with the shared helpers: attribution binding, one commit,
// and a rollback with timeout on error or panic. Every write of an admitted task shares this one
// actual transaction with the editing and terminology writers.
func (r *AutomationRepository) Within(ctx context.Context, actorID int64, run func(automation.Writer) error) error {
	return r.withinWriter(ctx, actorID, func(writer *automationWriter) error { return run(writer) })
}

// WithinExtraction exposes only the synchronous extraction port while sharing the real editing
// transaction. Neither this port nor the queued-task port starts a second transaction.
func (r *AutomationRepository) WithinExtraction(ctx context.Context, actorID int64, run func(automation.ExtractionWriter) error) error {
	return r.withinWriter(ctx, actorID, func(writer *automationWriter) error { return run(writer) })
}

func (r *AutomationRepository) withinWriter(ctx context.Context, actorID int64, run func(*automationWriter) error) error {
	return storageError(postgres.InTx(ctx, r.db, func(tx pgx.Tx) error {
		writer, err := newEditingWriter(ctx, tx, actorID)
		if err != nil {
			return err
		}
		return run(&automationWriter{
			documentWriter: &documentWriter{writer},
			queue:          r.queue,
		})
	}))
}
