package automation

import (
	"context"
	"errors"
	"strconv"
	"time"

	"golang.org/x/sync/singleflight"
)

type Service struct {
	repository Repository
	store      ImageReader
	analyzer   PageAnalyzer
	generator  TranslationGenerator
	runs       singleflight.Group
}

// Model calls run outside transactions. Once a paid response or failure has arrived,
// record it even if the worker deadline expired, so recovery cannot silently pay again.
// This context is only for the task receipt; text submission still uses the worker context.
func taskReceiptContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
}

// runExclusive joins a live invocation of this task instead of paying for the same model call
// twice. The group belongs to the shared service, not a copied worker, and releases on every
// return; a failed task can still run again when River retries it. No database connection is held.
// A manual retry may commit after the old run writes failed but before its flight returns. Only
// callers sharing that failure may resume it, or join the retry another caller already started.
// Failed/cancelled tasks never retry here, and a completed retry is harmless to run again.
func (s *Service) runExclusive(ctx context.Context, kind string, id int64, run func() error, retryReady func() (bool, error)) error {
	resumed := false
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		result := s.runs.DoChan(kind+":"+strconv.FormatInt(id, 10), func() (any, error) {
			return nil, run()
		})
		select {
		case <-ctx.Done():
			return ctx.Err()
		case value := <-result:
			if resumed || value.Err == nil || !value.Shared {
				return value.Err
			}
			ready, err := retryReady()
			if err != nil {
				return err
			}
			if !ready {
				return value.Err
			}
			resumed = true
		}
	}
}

func NewService(repository Repository, store ImageReader, analyzer PageAnalyzer, generator TranslationGenerator) (*Service, error) {
	if repository == nil {
		return nil, errors.New("automation service requires a repository")
	}
	return &Service{repository: repository, store: store, analyzer: analyzer, generator: generator}, nil
}

func (s *Service) Get(ctx context.Context, id int64) (PrefillTask, error) {
	return s.repository.Task(ctx, id)
}

func (s *Service) GetAnalysis(ctx context.Context, id int64) (AnalysisTask, error) {
	return s.repository.Analysis(ctx, id)
}
