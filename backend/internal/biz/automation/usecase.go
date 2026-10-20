package automation

import (
	"context"
	"errors"
	"time"
)

type Service struct {
	repository Repository
	store      ImageReader
	analyzer   PageAnalyzer
	generator  TranslationGenerator
	results    ResultStores
}

// ResultWriter declares transient delivery without exposing the storage adapter.
type ResultWriter[T any] interface {
	Store(context.Context, T) error
}
type ResultStores struct {
	Analysis ResultWriter[AnalysisTask]
	Prefill  ResultWriter[PrefillTask]
}

// Model calls run outside transactions. Once a paid response or failure has arrived,
// record it even if the worker deadline expired, so recovery cannot silently pay again.
// This context is only for the task receipt; text submission still uses the worker context.
func taskReceiptContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
}

func NewService(repository Repository, store ImageReader, analyzer PageAnalyzer, generator TranslationGenerator, results ...ResultStores) (*Service, error) {
	if repository == nil {
		return nil, errors.New("automation service requires a repository")
	}
	s := &Service{repository: repository, store: store, analyzer: analyzer, generator: generator}
	if len(results) > 0 {
		s.results = results[0]
	}
	return s, nil
}

func (s *Service) Get(ctx context.Context, id int64) (PrefillTask, error) {
	return s.repository.Task(ctx, id)
}

func (s *Service) GetAnalysis(ctx context.Context, id int64) (AnalysisTask, error) {
	return s.repository.Analysis(ctx, id)
}
