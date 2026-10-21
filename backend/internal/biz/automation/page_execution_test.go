package automation

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"poncis/backend/internal/biz/editing"
	"poncis/backend/internal/biz/tasks"
)

type analysisResultWriter func(context.Context, AnalysisTask) error

func (f analysisResultWriter) Store(ctx context.Context, value AnalysisTask) error {
	return f(ctx, value)
}

type transactionalAnalysis struct {
	*analysisExecutionFixture
	inside bool
}

func (f *transactionalAnalysis) ClaimAnalysis(context.Context, int64) (AnalysisTask, bool, error) {
	if f.analysis.Status != tasks.StatusQueued {
		return AnalysisTask{}, false, nil
	}
	f.analysis.Status = tasks.StatusRunning
	return f.analysis, true, nil
}

func (f *transactionalAnalysis) Within(ctx context.Context, work func(Writer) error) error {
	before, finishes := f.analysis, f.finishes
	f.inside = true
	err := work(f)
	f.inside = false
	if err != nil {
		f.analysis, f.finishes = before, finishes
	}
	return err
}

// The shared receipt boundary also covers analysis, whose typed validation and
// response assembly differ from prefill. Redis failure cannot commit success.
func TestSharedAnalysisExecutionRollsBackUndeliverableResult(t *testing.T) {
	logs := captureLogs(t)
	f := &transactionalAnalysis{analysisExecutionFixture: &analysisExecutionFixture{workflowFixture: &workflowFixture{
		page: analysisExecutionPage(), sources: []editing.Source{{ID: 7, Raw: "saved original", Order: 1}},
		analysis: AnalysisTask{Base: tasks.Base{ID: 31, Kind: tasks.KindAnalysis, ProjectID: 2, InitiatedBy: 9, Status: tasks.StatusQueued, QueuedAt: time.UnixMilli(1)}, PageID: 1},
	}}}
	key := new(int)
	ctx, cancel := context.WithCancel(context.WithValue(context.Background(), key, "request identity"))
	defer cancel()
	calls, stores := 0, 0
	cause := errors.New("disposable result store unavailable")
	service, _ := NewService(f, f, analysisModel(func(context.Context, PageAnalysisInput) (ModelResult, ModelMetadata, error) {
		calls++
		if f.inside {
			t.Fatal("model ran inside the receipt transaction")
		}
		cancel()
		return ModelResult{Items: []Item{analysisItem("line", 1, new(int64(7)), "recognized original")}}, ModelMetadata{}, nil
	}), nil, ResultStores{Analysis: analysisResultWriter(func(receipt context.Context, value AnalysisTask) error {
		stores++
		deadline, bounded := receipt.Deadline()
		if !f.inside || receipt.Err() != nil || !bounded || time.Until(deadline) <= 0 || time.Until(deadline) > 5*time.Second || receipt.Value(key) != "request identity" {
			t.Fatal("delivery lost the live bounded receipt transaction or request identity")
		}
		if value.Status != tasks.StatusSucceeded || value.Result == nil || len(value.Snapshot.Sources) != 1 {
			t.Fatal("analysis delivery lost its typed response", value)
		}
		return cause
	})})
	if value, err := service.ExecuteAnalysis(ctx, 31); !errors.Is(err, cause) || value.Result != nil || f.analysis.Status != tasks.StatusFailed || f.finishes != 0 || f.failed != 1 || f.writes != 0 || calls != 1 || stores != 1 {
		t.Fatal("failed delivery left a success, result or formal edit", value, err, f.analysis, f.finishes, f.failed, calls, stores)
	}
	if _, err := service.ExecuteAnalysis(context.Background(), 31); err != nil || calls != 1 || stores != 1 {
		t.Fatal("terminal analysis was paid or delivered again", err)
	}
	if len(errorRecords(t, logs)) != 1 || strings.Contains(logs.String(), "analysis completed") {
		t.Fatal("rolled-back success or duplicate failure was logged", logs.String())
	}
}

func TestSharedRecoveryPreservesQueuedAndTerminalReceipts(t *testing.T) {
	f := newExecutionFixture(t)
	logs := captureLogs(t)
	ctx := context.WithValue(context.Background(), f.key, "request value")
	service, _ := NewService(f, nil, nil, nil)
	if err := service.RecoverInterruptedPrefill(ctx, 30); err != nil || f.failCount != 0 || f.task.Status != tasks.StatusQueued {
		t.Fatal("redelivery closed an unclaimed task", err, f.task)
	}
	f.task.Status = tasks.StatusRunning
	if err := service.RecoverInterruptedPrefill(ctx, 30); err != nil || f.failCount != 1 || f.task.Status != tasks.StatusFailed {
		t.Fatal("interrupted execution was not closed", err, f.task)
	}
	if err := service.RecoverInterruptedPrefill(ctx, 30); err != nil || f.failCount != 1 {
		t.Fatal("terminal recovery attempted another transition", err)
	}
	if err := service.SettlePrefillFailure(ctx, 30); err != nil || strings.Count(logs.String(), "worker_interrupted") != 1 || strings.Contains(logs.String(), "execution_interrupted") {
		t.Fatal("terminal settlement was logged as another failure", err, logs.String())
	}
	f.task.Status = tasks.StatusQueued
	if err := service.SettlePrefillFailure(ctx, 30); err != nil || f.task.Status != tasks.StatusFailed || strings.Count(logs.String(), "execution_interrupted") != 1 {
		t.Fatal("exhausted queued work stayed active", err, f.task, logs.String())
	}
}
