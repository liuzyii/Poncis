package tasks

import (
	"context"
	"errors"
	"slices"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/iam"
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
	facts, err := s.repo.AccessFacts(ctx, actor.ID, teamID)
	if err != nil {
		return Access{}, err
	}
	if !actor.Admin && (!facts.Team.Exists || !facts.Team.Active) {
		return Access{}, &biz.Error{Code: biz.CodeForbidden, Message: "Permission denied"}
	}
	access := Access{Actor: actor, TeamID: teamID, Projects: make(map[int64]Permissions, len(facts.Projects))}
	for projectID, direct := range facts.Projects {
		permissions := iam.DefaultPermissions("project")
		if !actor.Admin {
			grants := iam.GrantSnapshot{Team: facts.Team, Direct: direct}
			permissions, _ = grants.Permissions(iam.Scope{Kind: "project", ID: projectID})
		}
		access.Projects[projectID] = Permissions{
			Read:   slices.Contains(permissions, iam.ReadProject) && slices.Contains(permissions, iam.ReadPage),
			Source: slices.Contains(permissions, iam.EditSource), Translation: slices.Contains(permissions, iam.EditTranslation),
			Prefill: slices.Contains(permissions, iam.Prefill), Manage: slices.Contains(permissions, iam.ManageProject),
			Export: slices.Contains(permissions, iam.Export),
		}
	}
	return access, nil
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

// Change freezes the complete retry target list before acting. Successful work
// is never selected, and the command does not depend on detail pagination.
func (s *Service) Change(ctx context.Context, access Access, id int64, retry bool) (ChangeResult, error) {
	out := ChangeResult{}
	if !retry {
		detail, err := s.repo.Detail(ctx, access, id, Filter{Limit: 1})
		if err != nil {
			return out, err
		}
		if !detail.Group.CanCancel {
			return out, &biz.Error{Code: biz.CodeForbidden, Message: "Task action is not permitted"}
		}
		if err = s.repo.CancelGroup(ctx, access, id); err != nil {
			return out, err
		}
		latest, err := s.repo.Detail(ctx, access, id, Filter{Limit: 1})
		out.Group, out.Changed = latest.Group, detail.Group.Counts.Queued+detail.Group.Counts.Running
		return out, err
	}
	selection, err := s.repo.RetryCandidates(ctx, access, id)
	if err != nil {
		return out, err
	}
	parent, ids := selection.Group, selection.TaskIDs
	if parent.DirectRetry {
		return out, &biz.Error{Code: biz.CodeInvalid, Message: "Retry a page through its task endpoint to receive its result"}
	}
	if !parent.CanRetry {
		return out, &biz.Error{Code: biz.CodeForbidden, Message: "Task action is not permitted"}
	}
	out.Skipped = selection.Skipped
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
