package queue

import (
	"context"
	"errors"
	"testing"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"poncis/backend/internal/biz/delivery"
	"poncis/backend/internal/biz/tasks"
	storagedata "poncis/backend/internal/data/storage"
)

type exhaustedExportRepository struct {
	delivery.ExportRepository
	record            delivery.ExportRecord
	runErr, settleErr error
	calls, failed     int
	cleanup           delivery.ObjectRef
}

func (r *exhaustedExportRepository) WithinExportExecution(ctx context.Context, _ int64, run func(delivery.ExportRepository) error) error {
	r.calls++
	if r.calls == 1 && r.runErr != nil {
		return r.runErr
	}
	if r.calls > 1 && r.settleErr != nil {
		return r.settleErr
	}
	return run(r)
}
func (r *exhaustedExportRepository) Export(context.Context, int64) (delivery.ExportRecord, error) {
	return r.record, nil
}
func (r *exhaustedExportRepository) FailExport(_ context.Context, _ int64, _ string, location delivery.ObjectRef) error {
	r.failed++
	r.record.Task.Status = "failed"
	r.cleanup = location
	return nil
}

type failingExportCleanupStore struct {
	delivery.ExportStore
	err     error
	deletes int
}

func (s *failingExportCleanupStore) Delete(context.Context, delivery.ObjectRef) error {
	s.deletes++
	return s.err
}
func TestExportLastDeliverySettlesOrKeepsItsCleanupResponsibility(t *testing.T) {
	for _, kind := range []string{"settle", "database-down", "busy", "already-succeeded"} {
		t.Run(kind, func(t *testing.T) {
			repo := &exhaustedExportRepository{record: delivery.ExportRecord{Task: delivery.ExportTask{Base: tasks.Base{ID: 1, Status: "running"}}, Output: delivery.ObjectRef{Path: "outputs/1.zip"}}, runErr: errors.New("lost receipt")}
			if kind == "database-down" {
				repo.settleErr = errors.New("connection unavailable")
			}
			if kind == "busy" {
				repo.runErr = delivery.ErrExportYield
			}
			if kind == "already-succeeded" {
				repo.record.Task.Status = "succeeded"
			}
			service, _ := delivery.NewExportService(repo, &failingExportCleanupStore{}, storagedata.NewExportBuffer, delivery.AssetOptions{})
			worker := TaskWorker{Exports: service}
			err := worker.runExport(context.Background(), 1, true)
			var snooze *river.JobSnoozeError
			if errors.As(err, &snooze) != (kind == "busy" || kind == "database-down") {
				t.Fatal("lost queue settlement responsibility", err)
			}
			if kind == "settle" && (repo.failed != 1 || repo.cleanup.Path != "outputs/1.zip") {
				t.Fatal(repo.failed, repo.cleanup)
			}
			if kind == "already-succeeded" && repo.failed != 0 {
				t.Fatal("uncertain successful receipt overwritten")
			}
		})
	}
}
func TestExportCleanupLastFailureIsDeferredWithoutHashingTheFile(t *testing.T) {
	repo := &exhaustedExportRepository{record: delivery.ExportRecord{Task: delivery.ExportTask{Base: tasks.Base{ID: 1, Status: "failed"}}}}
	store := &failingExportCleanupStore{err: errors.New("temporary storage outage")}
	service, _ := delivery.NewExportService(repo, store, storagedata.NewExportBuffer, delivery.AssetOptions{})
	worker := ExportCleanupWorker{Service: service}
	err := worker.Work(context.Background(), &river.Job[ExportCleanupArgs]{Args: ExportCleanupArgs{TaskID: 1, Location: delivery.ObjectRef{Path: "outputs/1.zip"}}, JobRow: &rivertype.JobRow{Attempt: 10, MaxAttempts: 10}})
	var snooze *river.JobSnoozeError
	if !errors.As(err, &snooze) || store.deletes != 1 {
		t.Fatal("cleanup responsibility discarded", err, store.deletes)
	}
	store.err = nil
	if err = worker.Work(context.Background(), &river.Job[ExportCleanupArgs]{Args: ExportCleanupArgs{TaskID: 1, Location: delivery.ObjectRef{Path: "outputs/1.zip"}}, JobRow: &rivertype.JobRow{Attempt: 10, MaxAttempts: 10}}); err != nil {
		t.Fatal(err)
	}
}
