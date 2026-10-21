package tasks

import (
	"context"
	"errors"

	"poncis/backend/internal/biz"
)

// ResultAvailability only probes disposable output. Durable task state and
// resource eligibility have already been established by the repository.
type ResultAvailability interface {
	AvailableMany(context.Context, []Metadata) (map[int64]bool, error)
}

type ResultSource struct {
	Kind         string
	Availability ResultAvailability
}

func resultSources(sources []ResultSource) (map[string]ResultAvailability, error) {
	results := make(map[string]ResultAvailability, len(sources))
	for _, source := range sources {
		switch source.Kind {
		case KindAnalysis, KindPrefill, KindTerms:
		default:
			return nil, errors.New("unsupported temporary task result source")
		}
		if source.Availability == nil || results[source.Kind] != nil {
			return nil, errors.New("temporary task result source is missing or duplicated")
		}
		results[source.Kind] = source.Availability
	}
	return results, nil
}

func (s *Service) attachResultAvailability(ctx context.Context, access Access, detail *Detail) error {
	// A shared artifact has its own ordinary permission and lifecycle checks.
	// Only model proposals are private, short-lived results owned by the initiator.
	for _, kind := range []string{KindAnalysis, KindPrefill, KindTerms} {
		identities := make([]Metadata, 0, len(detail.Items))
		for i := range detail.Items {
			item := &detail.Items[i]
			if item.Kind != kind || !item.Available {
				continue
			}
			if access.Actor.ID != detail.Group.InitiatedBy || item.Status != StatusSucceeded {
				item.Available = false
				continue
			}
			identities = append(identities, Metadata{ID: item.TaskID, Kind: item.Kind, ProjectID: item.ProjectID, InitiatedBy: detail.Group.InitiatedBy, QueuedAt: item.QueuedAt})
		}
		if len(identities) == 0 {
			continue
		}
		available := map[int64]bool{}
		if source := s.results[kind]; source != nil {
			var err error
			available, err = source.AvailableMany(ctx, identities)
			if err != nil {
				message := "Task result service unavailable"
				if kind == KindTerms {
					message = "Temporary terminology results are unavailable"
				}
				return &biz.Error{Code: biz.CodeUnavailable, Message: message, Cause: err}
			}
		}
		for i := range detail.Items {
			item := &detail.Items[i]
			if item.Kind == kind && item.Available {
				item.Available = available[item.TaskID]
			}
		}
	}
	return nil
}
