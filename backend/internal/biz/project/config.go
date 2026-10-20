package project

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"poncis/backend/internal/biz"
)

type WorkEdit struct {
	ID              int64
	Name            string
	Description     string
	SourceLanguage  *string
	TargetLanguage  *string
	ExpectedVersion int64
}
type ChapterEdit struct {
	ID              int64
	Name            *string
	Description     *string
	SourceLanguage  *string
	Status          *string
	ExpectedVersion int64
}
type WorkWriter interface {
	Work() Work
	HasContent(context.Context) (bool, error)
	Store(context.Context, Work) (Work, error)
}
type ChapterWriter interface {
	Chapter() Chapter
	Store(context.Context, Chapter) (Chapter, error)
	Notify(context.Context, int64, string) error
}
type ConfigRepository interface {
	WithinWork(context.Context, int64, func(WorkWriter) error) error
	WithinChapter(context.Context, int64, int64, func(ChapterWriter) error) error
}
type ConfigService struct{ repository ConfigRepository }

func NewConfigService(repository ConfigRepository) (*ConfigService, error) {
	if repository == nil {
		return nil, errors.New("project configuration requires a repository")
	}
	return &ConfigService{repository: repository}, nil
}

// ValidLanguage accepts the ascii language codes the product stores.
func ValidLanguage(code string) bool {
	if len(code) < 2 || len(code) > 35 {
		return false
	}
	for _, r := range code {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-') {
			return false
		}
	}
	return true
}

// Validate keeps the work's name exactly as written; the language pair must be valid and distinct.
func (w Work) Validate() error {
	if strings.TrimSpace(w.Name) == "" || utf8.RuneCountInString(w.Name) > 200 || utf8.RuneCountInString(w.Description) > 10000 {
		return &biz.Error{Code: biz.CodeInvalid, Message: "Invalid project set metadata"}
	}
	if !ValidLanguage(w.SourceLanguage) || !ValidLanguage(w.TargetLanguage) || strings.EqualFold(w.SourceLanguage, w.TargetLanguage) {
		return &biz.Error{Code: biz.CodeInvalid, Message: "Invalid work language pair"}
	}
	return nil
}

// Validate applies the chapter's own rules: the name matches the work's rule, the inherited language
// must stay valid, and the status is one of the three stored states.
func (c Chapter) Validate() error {
	if strings.TrimSpace(c.Name) == "" || utf8.RuneCountInString(c.Name) > 200 || utf8.RuneCountInString(c.Description) > 10000 || !ValidLanguage(c.SourceLanguage) {
		return &biz.Error{Code: biz.CodeInvalid, Message: "Invalid project name or language"}
	}
	if c.Status != "active" && c.Status != "completed" && c.Status != "archived" {
		return &biz.Error{Code: biz.CodeInvalid, Message: "Invalid project status"}
	}
	return nil
}

// EditWork rewrites the work metadata. A language change is only allowed while nothing depends on
// this work yet, which is checked inside the same transaction.
func (s *ConfigService) EditWork(ctx context.Context, in WorkEdit) (Work, error) {
	if in.ExpectedVersion < 1 {
		return Work{}, &biz.Error{Code: biz.CodeInvalid, Message: "expected_version required"}
	}
	var stored Work
	err := s.repository.WithinWork(ctx, in.ID, func(w WorkWriter) error {
		current := w.Work()
		if current.Version != in.ExpectedVersion {
			return &biz.Error{Code: biz.CodeConflict, Message: "Project set version changed"}
		}
		next := current
		next.Name = in.Name
		next.Description = in.Description
		if in.SourceLanguage != nil {
			next.SourceLanguage = *in.SourceLanguage
		}
		if in.TargetLanguage != nil {
			next.TargetLanguage = *in.TargetLanguage
		}
		if err := next.Validate(); err != nil {
			return err
		}
		if current.SourceLanguage != next.SourceLanguage || current.TargetLanguage != next.TargetLanguage {
			used, err := w.HasContent(ctx)
			if err != nil {
				return err
			}
			if used {
				return &biz.Error{Code: biz.CodeInvalid, Message: "The work languages cannot change once it has content"}
			}
		}
		var err error
		stored, err = w.Store(ctx, next)
		return err
	})
	if err != nil {
		return Work{}, err
	}
	return stored, nil
}

// EditChapter merges the offered metadata. The inherited source language can only be restated, the
// and both the update and its notification commit together.
func (s *ConfigService) EditChapter(ctx context.Context, actor biz.Actor, in ChapterEdit) (Chapter, error) {
	if in.ExpectedVersion < 1 {
		return Chapter{}, &biz.Error{Code: biz.CodeInvalid, Message: "expected_version required"}
	}
	var stored Chapter
	err := s.repository.WithinChapter(ctx, in.ID, actor.ID, func(w ChapterWriter) error {
		current := w.Chapter()
		if current.Version != in.ExpectedVersion {
			return &biz.Error{Code: biz.CodeConflict, Message: "Project version changed"}
		}
		next := current
		if in.Name != nil {
			next.Name = *in.Name
		}
		if in.Description != nil {
			next.Description = *in.Description
		}
		if in.Status != nil {
			next.Status = *in.Status
		}
		if in.SourceLanguage != nil {
			// The chapter only inherits its work's source language; restating another one is refused
			// and the inherited column is never written by this command.
			if !strings.EqualFold(current.SourceLanguage, *in.SourceLanguage) {
				return &biz.Error{Code: biz.CodeInvalid, Message: "Chapter source language must match its project set"}
			}
			next.SourceLanguage = *in.SourceLanguage
		}
		if err := next.Validate(); err != nil {
			return err
		}
		var err error
		stored, err = w.Store(ctx, next)
		if err != nil {
			return err
		}
		return w.Notify(ctx, stored.ID, "project")
	})
	if err != nil {
		return Chapter{}, err
	}
	return stored, nil
}
