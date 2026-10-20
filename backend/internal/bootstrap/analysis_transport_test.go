package bootstrap

import (
	"poncis/backend/internal/api"
	"poncis/backend/internal/biz/automation"
)

// The observer synchronizes the analysis subscription without replacing delivery.
type observedAnalysisSource struct {
	api.AnalysisResultSource
	ready chan int64
}

func (s *observedAnalysisSource) Subscribe(projectID, actorID int64) (<-chan automation.AnalysisTask, func()) {
	ch, stop := s.AnalysisResultSource.Subscribe(projectID, actorID)
	s.ready <- actorID
	return ch, stop
}
