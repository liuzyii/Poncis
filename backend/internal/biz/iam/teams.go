package iam

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"poncis/backend/internal/biz"
)

type Team struct {
	ID          int64
	Name        string
	Description string
	JoinPolicy  string
	Version     int64
}
type TeamDraft struct {
	Name        string
	Description string
}
type TeamEdit struct {
	ID              int64
	Name            *string
	Description     *string
	JoinPolicy      *string
	ExpectedVersion int64
}
type TeamQuery struct {
	ViewerID int64
	AllTeams bool
	Page     biz.Page
}
type TeamWriter interface {
	Team() Team
	Store(context.Context, Team) (Team, error)
}
type TeamRepository interface {
	Teams(context.Context, TeamQuery) ([]Team, error)
	CurrentTeam(context.Context, int64, int64, bool) (Team, error)
	Team(context.Context, int64) (Team, error)
	CreateTeam(context.Context, int64, TeamDraft, []RoleTemplate) (Team, error)
	WithinTeam(context.Context, int64, func(TeamWriter) error) error
}
type TeamService struct{ repository TeamRepository }

func NewTeamService(repository TeamRepository) (*TeamService, error) {
	if repository == nil {
		return nil, errors.New("team service requires a repository")
	}
	return &TeamService{repository: repository}, nil
}

// Validate applies Unicode character limits to user-facing metadata. Blank is only a validation
// question, so the text itself is never trimmed.
func (d TeamDraft) Validate() error {
	if strings.TrimSpace(d.Name) == "" || utf8.RuneCountInString(d.Name) > 200 || utf8.RuneCountInString(d.Description) > 10000 {
		return &biz.Error{Code: biz.CodeInvalid, Message: "Invalid team metadata"}
	}
	return nil
}

// Teams lists the teams the actor may see: every team for an administrator, and for anyone else
// only teams where an active membership role carries project reading.
func (s *TeamService) Teams(ctx context.Context, actor biz.Actor, page biz.Page) (biz.PageResult[Team], error) {
	if err := page.Validate(); err != nil {
		return biz.PageResult[Team]{}, err
	}
	teams, err := s.repository.Teams(ctx, TeamQuery{
		ViewerID: actor.ID,
		AllTeams: actor.Admin,
		Page:     biz.Page{After: page.After, Limit: page.Limit + 1},
	})
	if err != nil {
		return biz.PageResult[Team]{}, err
	}
	return biz.FinishPage(teams, page, func(team Team) int64 { return team.ID }), nil
}

// CurrentTeam resolves the team the actor is working in: the selected one, or the lowest
// identifier among their own active memberships. An unknown or unreachable team is not found.
func (s *TeamService) CurrentTeam(ctx context.Context, actor biz.Actor, selected int64) (Team, error) {
	return s.repository.CurrentTeam(ctx, actor.ID, selected, actor.Admin)
}

// Team reads one team; a missing row is not found.
func (s *TeamService) Team(ctx context.Context, id int64) (Team, error) {
	return s.repository.Team(ctx, id)
}

// Create builds a team from the application's team templates. The account comes from the already
// authenticated request, so it is neither read nor checked again here.
func (s *TeamService) Create(ctx context.Context, actor biz.Actor, draft TeamDraft) (Team, error) {
	if err := draft.Validate(); err != nil {
		return Team{}, err
	}
	return s.repository.CreateTeam(ctx, actor.ID, draft, RoleTemplates("team"))
}

// Edit merges the supplied fields into the locked team and stores it once; the stored version
// decides, so a stale writer is told about the conflict.
func (s *TeamService) Edit(ctx context.Context, in TeamEdit) (Team, error) {
	if in.ExpectedVersion < 1 {
		return Team{}, &biz.Error{Code: biz.CodeInvalid, Message: "expected_version required"}
	}
	var updated Team
	err := s.repository.WithinTeam(ctx, in.ID, func(w TeamWriter) error {
		current := w.Team()
		if current.Version != in.ExpectedVersion {
			return &biz.Error{Code: biz.CodeConflict, Message: "Team version changed"}
		}
		next := current
		if in.Name != nil {
			next.Name = *in.Name
		}
		if in.Description != nil {
			next.Description = *in.Description
		}
		if in.JoinPolicy != nil {
			if *in.JoinPolicy != "closed" && *in.JoinPolicy != "approval" && *in.JoinPolicy != "open" {
				return &biz.Error{Code: biz.CodeInvalid, Message: "Invalid join policy"}
			}
			next.JoinPolicy = *in.JoinPolicy
		}
		if err := (TeamDraft{Name: next.Name, Description: next.Description}).Validate(); err != nil {
			return err
		}
		var err error
		updated, err = w.Store(ctx, next)
		return err
	})
	if err != nil {
		return Team{}, err
	}
	return updated, nil
}
