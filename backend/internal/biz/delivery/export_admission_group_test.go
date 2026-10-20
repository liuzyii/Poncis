package delivery

import (
	"context"
	"errors"
	"testing"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/tasks"
)

type exportAdmissionFixture struct {
	ExportRepository
	ExportWriter
	created     int64
	queued      bool
	createError error
}

func (*exportAdmissionFixture) Asset(context.Context, int64) (Asset, error) { return Asset{}, nil }

func (f *exportAdmissionFixture) WithinExport(ctx context.Context, _ int64, run func(ExportWriter) error) error {
	return run(f)
}
func (*exportAdmissionFixture) Freeze(context.Context, int64, ExportInput) (Snapshot, error) {
	return Snapshot{Project: SnapshotProject{ID: 2}}, nil
}
func (f *exportAdmissionFixture) CreateExport(context.Context, int64, int64, ExportInput, Snapshot) (ExportTask, error) {
	if f.createError != nil {
		return ExportTask{}, f.createError
	}
	f.created++
	return ExportTask{Base: tasks.Base{ID: 29 + f.created}}, nil
}
func (f *exportAdmissionFixture) EnqueueExport(context.Context, int64) error {
	f.queued = true
	return nil
}
func TestExportAdmissionRecordsNormalizedFormatAndScopeOnce(t *testing.T) {
	for _, page := range []bool{false, true} {
		f := &exportAdmissionFixture{}
		s, err := NewExportService(f, &exportReceiptStore{}, exportTestBuffer(t), AssetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		input := ExportInput{}
		if page {
			input.ScopePageID = new(int64(1))
		}
		for index := range 2 {
			id, err := s.Create(context.Background(), biz.Actor{ID: 9}, 2, input)
			if err != nil || id != int64(30+index) || f.created != int64(index+1) || !f.queued {
				t.Fatal("submission did not create its independent run and queue job", id, f.created, f.queued, err)
			}
		}
	}
}

func TestExportAdmissionPropagatesCreateFailureBeforeEnqueue(t *testing.T) {
	f := &exportAdmissionFixture{createError: errors.New("run write failed")}
	s, err := NewExportService(f, &exportReceiptStore{}, exportTestBuffer(t), AssetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create(context.Background(), biz.Actor{ID: 9}, 2, ExportInput{}); !errors.Is(err, f.createError) || f.queued {
		t.Fatal("failed run admission was published or queued", f.created, f.queued, err)
	}
}
