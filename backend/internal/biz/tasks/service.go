package tasks

import (
	"context"
	"errors"
	"strconv"

	"poncis/backend/internal/biz"
)

type Controller interface {
	RetryBatch(context.Context, biz.Actor, Record, []int64) (int64, error)
}

type Service struct {
	repo    Repository
	control Controller
	results map[string]ResultAvailability
}

func NewService(repo Repository, control Controller, sources ...ResultSource) (*Service, error) {
	if repo == nil || control == nil {
		return nil, errors.New("task records and controls are required")
	}
	results, err := resultSources(sources)
	if err != nil {
		return nil, err
	}
	return &Service{repo: repo, control: control, results: results}, nil
}
func (s *Service) Capabilities(ctx context.Context, actor biz.Actor, teamID int64) (Access, error) {
	return s.repo.Capabilities(ctx, actor, teamID)
}
func (s *Service) Scope(ctx context.Context, id int64) (GroupScope, error) {
	return s.repo.Scope(ctx, id)
}
func (s *Service) List(ctx context.Context, access Access, filter Filter) (Page, error) {
	return s.repo.List(ctx, access, filter)
}
func (s *Service) Detail(ctx context.Context, access Access, id int64, filter Filter) (Detail, error) {
	detail, err := s.repo.Detail(ctx, access, id, filter)
	if err != nil {
		return Detail{}, err
	}
	if err := s.attachResultAvailability(ctx, access, &detail); err != nil {
		return Detail{}, err
	}
	return detail, nil
}

type ChangeResult struct {
	Group   Group `json:"group"`
	GroupID int64 `json:"group_id,omitempty,string"`
	Changed int   `json:"changed"`
	Skipped int   `json:"skipped"`
}

// Change freezes the concrete target list before acting. A state change never
// shifts subsequent pages, and successful work is never selected for a retry.
func (s *Service) Change(ctx context.Context, access Access, id int64, retry bool) (ChangeResult, error) {
	out := ChangeResult{}
	detail, err := s.repo.Detail(ctx, access, id, Filter{Limit: 500})
	if err != nil {
		return out, err
	}
	if retry && detail.Group.DirectRetry {
		return out, &biz.Error{Code: biz.CodeInvalid, Message: "Retry a page through its task endpoint to receive its result"}
	}
	if (retry && !detail.Group.CanRetry) || (!retry && !detail.Group.CanCancel) {
		return out, &biz.Error{Code: biz.CodeForbidden, Message: "Task action is not permitted"}
	}
	if !retry {
		if err = s.repo.CancelGroup(ctx, access, id); err != nil {
			return out, err
		}
		latest, err := s.repo.Detail(ctx, access, id, Filter{Limit: 1})
		out.Group, out.Changed = latest.Group, detail.Group.Counts.Queued+detail.Group.Counts.Running
		return out, err
	}
	parent := detail.Group
	items := append([]Item{}, detail.Items...)
	for detail.NextCursor != "" {
		after, parseErr := strconv.ParseInt(detail.NextCursor, 10, 64)
		if parseErr != nil || after <= 0 {
			return out, &biz.Error{Code: biz.CodeInvalid, Message: "Invalid task detail cursor"}
		}
		detail, err = s.repo.Detail(ctx, access, id, Filter{Limit: 500, After: after})
		if err != nil {
			return out, err
		}
		items = append(items, detail.Items...)
	}
	ids := []int64{}
	for _, item := range items {
		if item.CanRetry {
			ids = append(ids, item.TaskID)
		} else {
			out.Skipped++
		}
	}
	out.GroupID, err = s.control.RetryBatch(ctx, access.Actor, Record{Kind: parent.Kind, Scope: parent.Scope, Mode: parent.Mode, ProjectSetID: parent.ProjectSetID, ProjectID: parent.ProjectID, PageID: parent.PageID, ActorID: access.Actor.ID}, ids)
	if err != nil {
		return out, err
	}
	out.Group, out.Changed = parent, len(ids)
	return out, nil
}

func (s *Service) Delete(ctx context.Context, access Access, id int64) error {
	detail, err := s.repo.Detail(ctx, access, id, Filter{Limit: 1})
	if err != nil {
		return err
	}
	if !detail.Group.CanDelete {
		return &biz.Error{Code: biz.CodeConflict, Message: "Running tasks cannot be deleted"}
	}
	return s.repo.DeleteGroup(ctx, access, id)
}

func (s *Service) DeleteTyped(ctx context.Context, access Access, kind string, id int64) error {
	groupID, err := s.repo.GroupIDForTask(ctx, kind, id)
	if err != nil {
		return err
	}
	scope, err := s.repo.Scope(ctx, groupID)
	if err != nil {
		return err
	}
	access.TeamID = scope.TeamID
	return s.Delete(ctx, access, groupID)
}
