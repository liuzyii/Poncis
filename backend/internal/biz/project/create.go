package project

import (
	"context"
	"errors"
	"strings"

	"poncis/backend/internal/biz"
)

type WorkDraft struct {
	TeamID         int64
	Name           string
	Description    string
	SourceLanguage string
	TargetLanguage string
}
type ChapterDraft struct {
	TeamID         int64
	ProjectSetID   int64
	Name           string
	Description    string
	SourceLanguage string
	Tags           []string
}
type CreationWriter interface {
	Work() Work
	Create(context.Context, ChapterDraft) (Chapter, error)
	InitializeCreator(context.Context, int64, int64) error
	Notify(context.Context, int64) error
}
type CreationRepository interface {
	CreateWork(context.Context, WorkDraft) (Work, error)
	WithinCreation(context.Context, int64, int64, func(CreationWriter) error) error
}
type CreationService struct{ repository CreationRepository }

func NewCreationService(repository CreationRepository) (*CreationService, error) {
	if repository == nil {
		return nil, errors.New("project creation requires a repository")
	}
	return &CreationService{repository: repository}, nil
}

// CreateWork stores one work once its metadata and language pair are valid. The unnamed shared term
// base belongs to the database.
func (s *CreationService) CreateWork(ctx context.Context, in WorkDraft) (Work, error) {
	work := Work{
		TeamID:         in.TeamID,
		Name:           in.Name,
		Description:    in.Description,
		SourceLanguage: in.SourceLanguage,
		TargetLanguage: in.TargetLanguage,
	}
	if err := work.Validate(); err != nil {
		return Work{}, err
	}
	return s.repository.CreateWork(ctx, in)
}

// CreateChapter creates one chapter inside its work: the locked work decides the team and the
// inherited source language, and the creating account becomes the chapter's creator in the same
// transaction. No target is created or changed here.
func (s *CreationService) CreateChapter(ctx context.Context, actor biz.Actor, in ChapterDraft) (Chapter, error) {
	tags, err := normalizedTags(in.Tags)
	if err != nil {
		return Chapter{}, err
	}
	chapter := Chapter{
		TeamID:         in.TeamID,
		ProjectSetID:   in.ProjectSetID,
		Name:           in.Name,
		Description:    in.Description,
		SourceLanguage: in.SourceLanguage,
		Status:         "active",
		Tags:           tags,
	}
	if err := chapter.Validate(); err != nil {
		return Chapter{}, err
	}
	draft := in
	draft.Tags = chapter.Tags
	var created Chapter
	err = s.repository.WithinCreation(ctx, in.ProjectSetID, actor.ID, func(w CreationWriter) error {
		work := w.Work()
		if work.TeamID != in.TeamID {
			return &biz.Error{Code: biz.CodeInvalid, Message: "The work belongs to another team"}
		}
		if !strings.EqualFold(work.SourceLanguage, in.SourceLanguage) {
			return &biz.Error{Code: biz.CodeInvalid, Message: "Chapter source language must match its project set"}
		}
		value, err := w.Create(ctx, draft)
		if err != nil {
			return err
		}
		if err = w.InitializeCreator(ctx, value.ID, actor.ID); err != nil {
			return err
		}
		if err = w.Notify(ctx, value.ID); err != nil {
			return err
		}
		created = value
		return nil
	})
	if err != nil {
		return Chapter{}, err
	}
	return created, nil
}
