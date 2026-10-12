package project

import (
	"context"
	"errors"
	"poncis/backend/internal/biz"
)

// ListQuery is built from server identity. TeamID can only narrow a permitted scope.
type ListQuery struct {
	ViewerID int64
	Admin    bool
	TeamID   int64
	Page     biz.Page
}

type RecentQuery struct {
	ViewerID int64
	Admin    bool
	TeamID   int64
}

type Reader interface {
	Works(context.Context, ListQuery) ([]Work, error)
	Work(context.Context, int64) (Work, error)
	Chapters(context.Context, ListQuery) ([]Chapter, error)
	Chapter(context.Context, int64) (Chapter, error)
	Targets(context.Context, int64) ([]Target, error)
	Recent(context.Context, RecentQuery) ([]RecentChapter, error)
	Statistics(context.Context, int64) (Statistics, error)
}

type Service struct{ reader Reader }

func NewService(reader Reader) (*Service, error) {
	if reader == nil {
		return nil, errors.New("project service requires a reader")
	}
	return &Service{reader: reader}, nil
}

// Works lists the works a viewer may see. The viewer comes from the server session, and an
// ordinary account must have an identity because only its own memberships can make works visible.
func (s *Service) Works(ctx context.Context, actor biz.Actor, teamID int64, page biz.Page) (biz.PageResult[Work], error) {
	if err := page.Validate(); err != nil {
		return biz.PageResult[Work]{}, err
	}
	if actor.ID <= 0 && !actor.Admin {
		return biz.PageResult[Work]{}, &biz.Error{Code: biz.CodeUnauthorized, Message: "A signed-in account is required"}
	}
	works, err := s.reader.Works(ctx, ListQuery{
		ViewerID: actor.ID,
		Admin:    actor.Admin,
		TeamID:   teamID,
		Page:     biz.Page{After: page.After, Limit: page.Limit + 1},
	})
	if err != nil {
		return biz.PageResult[Work]{}, err
	}
	return biz.FinishPage(works, page, func(work Work) int64 { return work.ID }), nil
}

// Work reads one work; a missing row is not found.
func (s *Service) Work(ctx context.Context, id int64) (Work, error) {
	return s.reader.Work(ctx, id)
}

// Chapters lists the chapters a viewer may read. The reader already restricts the candidates to
// readable ones, so paging cannot return an empty page while later readable chapters exist.
func (s *Service) Chapters(ctx context.Context, actor biz.Actor, teamID int64, page biz.Page) (biz.PageResult[Chapter], error) {
	if err := page.Validate(); err != nil {
		return biz.PageResult[Chapter]{}, err
	}
	if actor.ID <= 0 && !actor.Admin {
		return biz.PageResult[Chapter]{}, &biz.Error{Code: biz.CodeUnauthorized, Message: "A signed-in account is required"}
	}
	chapters, err := s.reader.Chapters(ctx, ListQuery{
		ViewerID: actor.ID,
		Admin:    actor.Admin,
		TeamID:   teamID,
		Page:     biz.Page{After: page.After, Limit: page.Limit + 1},
	})
	if err != nil {
		return biz.PageResult[Chapter]{}, err
	}
	return biz.FinishPage(chapters, page, func(chapter Chapter) int64 { return chapter.ID }), nil
}

// Chapter reads one chapter with the work it belongs to and that project's targets.
func (s *Service) Chapter(ctx context.Context, id int64) (ChapterDetails, error) {
	chapter, err := s.reader.Chapter(ctx, id)
	if err != nil {
		return ChapterDetails{}, err
	}
	work, err := s.reader.Work(ctx, chapter.ProjectSetID)
	if err != nil {
		return ChapterDetails{}, err
	}
	targets, err := s.reader.Targets(ctx, chapter.ID)
	if err != nil {
		return ChapterDetails{}, err
	}
	return ChapterDetails{Chapter: chapter, Work: work, Targets: targets}, nil
}

// Targets lists the targets of one existing project. A project without targets is an empty list.
func (s *Service) Targets(ctx context.Context, projectID int64) ([]Target, error) {
	return s.reader.Targets(ctx, projectID)
}

func (s *Service) Statistics(ctx context.Context, projectID int64) (Statistics, error) {
	return s.reader.Statistics(ctx, projectID)
}

// Recent lists the caller's own most recently edited chapters of one explicit team. The viewer is
// required even for an administrator, because the ledger holds personal edit facts.
func (s *Service) Recent(ctx context.Context, actor biz.Actor, teamID int64) ([]RecentChapter, error) {
	if actor.ID <= 0 {
		return nil, &biz.Error{Code: biz.CodeUnauthorized, Message: "A signed-in account is required"}
	}
	if teamID <= 0 {
		return nil, &biz.Error{Code: biz.CodeInvalid, Message: "A team is required"}
	}
	return s.reader.Recent(ctx, RecentQuery{ViewerID: actor.ID, Admin: actor.Admin, TeamID: teamID})
}
