package automation

import (
	"context"

	"poncis/backend/internal/biz/delivery"
	"poncis/backend/internal/biz/editing"
)

// Writer shares the actual transaction with editing submissions.
// It never accepts or resolves a user's roles after work has been admitted.
type Writer interface {
	editing.CurrentWriter
	editing.SourceWriter
	editing.SourceCreator
	LanguagePair(context.Context, int64, int64) (LanguagePair, error)
	SourceLanguage(context.Context, int64) (string, error)
	Pages(context.Context, int64, *int64) ([]editing.File, error)
	LiveSources(context.Context, int64) ([]editing.Source, error)
	EmptyDiscovery(context.Context, editing.FileVersion) (bool, error)
	CaptureContext(context.Context, int64, int64, int64) (TranslationContext, []TermReference, error)
	Operation(context.Context, int64, int64, string, string, any, func() ([]int64, error)) ([]int64, error)
	CreateTask(context.Context, int64, int64, int64, string, Input) (PrefillTask, error)
	EnqueueTask(context.Context, int64) error
	EnqueueTaskBatch(context.Context, []int64) error
	LockTask(context.Context, int64) (PrefillTask, error)
	CancelTask(context.Context, PrefillTask) (PrefillTask, error)
	RetryTask(context.Context, PrefillTask) (PrefillTask, error)
	FinishTask(context.Context, PrefillTask, int, int, map[string]int64) error
	StageTask(context.Context, PrefillTask) error
	CreateAnalysis(context.Context, int64, int64, int64, AnalyzeArguments, AnalysisSnapshot, int) (AnalysisTask, error)
	EnqueueAnalysis(context.Context, int64) error
	EnqueueAnalysisBatch(context.Context, []int64) error
	LockAnalysis(context.Context, int64) (AnalysisTask, error)
	ChangeAnalysis(context.Context, AnalysisTask, bool) (AnalysisTask, error)
	FinishAnalysis(context.Context, AnalysisTask, int, int, map[string]int64) error
	StageAnalysis(context.Context, AnalysisTask) error
}
type Repository interface {
	delivery.AssetReader
	Task(context.Context, int64) (PrefillTask, error)
	Analysis(context.Context, int64) (AnalysisTask, error)
	File(context.Context, int64) (editing.File, error)
	Within(context.Context, int64, func(Writer) error) error
	ClaimTask(context.Context, int64) (PrefillTask, bool, error)
	ClaimAnalysis(context.Context, int64) (AnalysisTask, bool, error)
	SaveTaskResponse(context.Context, int64, ModelResult, ModelMetadata) (PrefillTask, error)
	SaveAnalysisResponse(context.Context, int64, ModelResult, ModelMetadata) (AnalysisTask, error)
	FailTask(context.Context, int64, string) error
	FailAnalysis(context.Context, int64, string) error
}

// Submission ports expose only the editing commands and receipt each workflow consumes.
type prefillSubmission interface {
	editing.CurrentWriter
	editing.SourceCreator
	LoadSource(context.Context, int64) (editing.SourcePage, error)
	FinishTask(context.Context, PrefillTask, int, int, map[string]int64) error
}

type analysisSubmission interface {
	editing.SourceWriter
	editing.SourceCreator
	FinishAnalysis(context.Context, AnalysisTask, int, int, map[string]int64) error
}
