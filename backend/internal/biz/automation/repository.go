package automation

import (
	"context"

	"poncis/backend/internal/biz/delivery"
	"poncis/backend/internal/biz/editing"
	"poncis/backend/internal/biz/tasks"
)

// Writer reads editing inputs under their resource locks and records task execution.
// It cannot save source or translation content, and never resolves roles after admission.
type Writer interface {
	tasks.Recorder
	LockPage(context.Context, int64) (editing.PageState, error)
	Notify(context.Context, int64, int64, string) error
	LanguagePair(context.Context, int64) (LanguagePair, error)
	SourceLanguage(context.Context, int64) (string, error)
	Pages(context.Context, int64, *int64) ([]editing.Page, error)
	LiveSources(context.Context, int64) ([]editing.Source, error)
	CaptureContext(context.Context, int64, int64) (TranslationContext, []TermReference, error)
	CreateTask(context.Context, int64, int64, Input) (PrefillTask, error)
	EnqueueTask(context.Context, int64) error
	EnqueueTaskBatch(context.Context, []int64) error
	LockTask(context.Context, int64) (PrefillTask, error)
	CancelTask(context.Context, PrefillTask) (PrefillTask, error)
	RetryTask(context.Context, PrefillTask) (PrefillTask, error)
	CompleteTask(context.Context, PrefillTask) (PrefillTask, error)
	CreateAnalysis(context.Context, int64, int64, int64, int) (AnalysisTask, error)
	EnqueueAnalysis(context.Context, int64) error
	EnqueueAnalysisBatch(context.Context, []int64) error
	LockAnalysis(context.Context, int64) (AnalysisTask, error)
	ChangeAnalysis(context.Context, AnalysisTask, bool) (AnalysisTask, error)
	CompleteAnalysis(context.Context, AnalysisTask) (AnalysisTask, error)
}

func taskTargets(ids []int64) []tasks.Target {
	targets := make([]tasks.Target, len(ids))
	for i, id := range ids {
		targets[i].TaskID = id
	}
	return targets
}

type Repository interface {
	delivery.AssetReader
	Task(context.Context, int64) (PrefillTask, error)
	Analysis(context.Context, int64) (AnalysisTask, error)
	Page(context.Context, int64) (editing.Page, error)
	Within(context.Context, int64, func(Writer) error) error
	ClaimTask(context.Context, int64) (PrefillTask, bool, error)
	ClaimAnalysis(context.Context, int64) (AnalysisTask, bool, error)
	FailTask(context.Context, int64) (bool, error)
	FailAnalysis(context.Context, int64) (bool, error)
}
