package terminology

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"poncis/backend/internal/biz"
)

type Base struct {
	ID             int64
	ProjectSetID   int64
	SourceLanguage string
	TargetLanguage string
	Version        int64
}

const (
	TypePerson = 1
	TypePlace  = 2
	TypeTime   = 3
	TypeItem   = 4
	TypeSkill  = 5
	TypeEvent  = 6
	TypeOther  = 999
)

type Term struct {
	ID                int64
	TermBaseID        int64
	Source            string
	Target            string
	Tip               string
	Type              int
	SourceProjectName string
	CreatedBy         *int64
	CreatorName       string
	CreatedAt         time.Time
}
type Draft struct {
	Source string
	Target string
	Tip    string
	Type   int
}
type Cursor struct {
	CreatedAt time.Time
	ID        int64
}
type Query struct {
	After *Cursor
	Limit int
}
type BaseQuery struct {
	ViewerID int64
	TeamID   int64
	AllTeams bool
	Page     biz.Page
}
type TermContext struct {
	Base  Base
	Terms []Term
}
type Conflict struct {
	Source   string
	Existing string
	Proposed string
}
type MergeResult struct {
	Added     []Term
	Existed   int
	Conflicts []Conflict
}
type AddCommand struct {
	BaseID          int64
	SourceProjectID int64
	Draft           Draft
}
type EditCommand struct {
	ID     int64
	Draft  Draft
	Remove bool
}
type Reader interface {
	Bases(context.Context, BaseQuery) ([]Base, error)
	BaseForSet(context.Context, int64) (Base, error)
	Base(context.Context, int64) (Base, error)
	Term(context.Context, int64) (Term, error)
	History(context.Context, int64) ([]Revision, error)
	Terms(context.Context, int64, Query) ([]Term, error)
	Context(context.Context, int64) (TermContext, error)
}
type Writer interface {
	Term(context.Context, int64) (Term, error)
	All(context.Context) ([]Term, error)
	SourceProjectName(context.Context, int64) (string, error)
	// Add appends the first record of one natural group. The creator account is
	// the actor bound to the transaction; only the display name is supplied here.
	Add(context.Context, Draft, string, string) (Term, error)
	// Store appends another record to an existing natural group instead of
	// rewriting the current one.
	Store(context.Context, Term) (Term, error)
	// Remove deletes every record of the term's natural group.
	Remove(context.Context, Term) error
	Touch(context.Context) error
}
type Repository interface {
	Reader
	Within(context.Context, int64, int64, func(Writer) error) error
}
type Service struct{ repository Repository }

func NewService(repository Repository) (*Service, error) {
	if repository == nil {
		return nil, errors.New("terminology service requires a repository")
	}
	return &Service{repository: repository}, nil
}

// Validate keeps the stored strings exactly as proposed: a term is compared literally, so trimming
// or case folding here would silently change what a translator sees. Blank input is only a
// validation question, never a rewrite.
func (d Draft) Validate() error {
	if d.Type != TypePerson && d.Type != TypePlace && d.Type != TypeTime && d.Type != TypeItem && d.Type != TypeSkill && d.Type != TypeEvent && d.Type != TypeOther {
		return &biz.Error{Code: biz.CodeInvalid, Message: "Invalid terminology type"}
	}
	if strings.TrimSpace(d.Source) == "" || (d.Target != "" && strings.TrimSpace(d.Target) == "") ||
		utf8.RuneCountInString(d.Source) > 40 || utf8.RuneCountInString(d.Target) > 40 || utf8.RuneCountInString(d.Tip) > 140 {
		return &biz.Error{Code: biz.CodeInvalid, Message: "Source terms require 1-40 characters, translations at most 40 and tips at most 140"}
	}
	return nil
}

// Validate bounds one page of terms and refuses a cursor that could not have been issued. The
// identifier shape itself is the transport's business.
func (q Query) Validate() error {
	if q.Limit < 1 || q.Limit > 500 {
		return &biz.Error{Code: biz.CodeInvalid, Message: "limit must be between 1 and 500"}
	}
	if q.After != nil && (q.After.ID <= 0 || q.After.CreatedAt.IsZero()) {
		return &biz.Error{Code: biz.CodeInvalid, Message: "Invalid term cursor"}
	}
	return nil
}

// Bases lists the shared banks the actor may see. The viewer and the administrator flag come from
// the server session, and an ordinary account only reaches the teams it is currently active in.
func (s *Service) Bases(ctx context.Context, actor biz.Actor, teamID int64, page biz.Page) (biz.PageResult[Base], error) {
	if err := page.Validate(); err != nil {
		return biz.PageResult[Base]{}, err
	}
	bases, err := s.repository.Bases(ctx, BaseQuery{
		ViewerID: actor.ID,
		TeamID:   teamID,
		AllTeams: actor.Admin,
		Page:     biz.Page{After: page.After, Limit: page.Limit + 1},
	})
	if err != nil {
		return biz.PageResult[Base]{}, err
	}
	return biz.FinishPage(bases, page, func(base Base) int64 { return base.ID }), nil
}

// BaseForSet reads the one unnamed bank a project set owns.
func (s *Service) BaseForSet(ctx context.Context, id int64) (Base, error) {
	return s.repository.BaseForSet(ctx, id)
}

// Terms lists one bank newest first. One record beyond the page is requested so the caller can
// decide whether a next cursor exists. An unknown bank is reported rather than answered with an
// empty list.
func (s *Service) Terms(ctx context.Context, id int64, q Query) ([]Term, error) {
	if err := q.Validate(); err != nil {
		return nil, err
	}
	if _, err := s.repository.Base(ctx, id); err != nil {
		return nil, err
	}
	return s.repository.Terms(ctx, id, Query{After: q.After, Limit: q.Limit + 1})
}

// Context is the shared bank of one project; clients match the visible originals locally.
func (s *Service) Context(ctx context.Context, projectID int64) (TermContext, error) {
	return s.repository.Context(ctx, projectID)
}

// requireFreeSource rejects a save whose exact source already names another current term in the
// same bank. The writer already holds the bank row lock, so concurrent writers cannot both pass
// this check. Names are compared literally; trimming or case folding would change the key.
func requireFreeSource(ctx context.Context, w Writer, source string) error {
	terms, err := w.All(ctx)
	if err != nil {
		return err
	}
	for _, term := range terms {
		if term.Source == source {
			return &biz.Error{Code: biz.CodeConflict, Message: "Term source already exists"}
		}
	}
	return nil
}

// Add appends one human term: the real actor as creator, and one record of the
// shared bank. The source must not already be current in the bank.
func (s *Service) Add(ctx context.Context, actor biz.Actor, in AddCommand) (Term, error) {
	if actor.ID <= 0 {
		return Term{}, &biz.Error{Code: biz.CodeInvalid, Message: "Term author required"}
	}
	if in.SourceProjectID < 0 {
		return Term{}, &biz.Error{Code: biz.CodeInvalid, Message: "Invalid source project"}
	}
	if err := in.Draft.Validate(); err != nil {
		return Term{}, err
	}
	var stored Term
	err := s.repository.Within(ctx, in.BaseID, actor.ID, func(w Writer) error {
		name := ""
		if in.SourceProjectID != 0 {
			var err error
			name, err = w.SourceProjectName(ctx, in.SourceProjectID)
			if err != nil {
				return err
			}
		}
		if err := requireFreeSource(ctx, w, in.Draft.Source); err != nil {
			return err
		}
		term, err := w.Add(ctx, in.Draft, actor.Name, name)
		if err != nil {
			return err
		}
		if err = w.Touch(ctx); err != nil {
			return err
		}
		stored = term
		return nil
	})
	if err != nil {
		return Term{}, err
	}
	return stored, nil
}

// Edit saves a term or removes it. The record identifier is the current token of its natural
// group. A save of target, tip or type appends one record; a changed source removes the old group
// and appends the new group in the same transaction, so old text can never revive a previous value.
func (s *Service) Edit(ctx context.Context, actor biz.Actor, in EditCommand) (Term, error) {
	if actor.ID <= 0 {
		return Term{}, &biz.Error{Code: biz.CodeInvalid, Message: "Term author required"}
	}
	if !in.Remove {
		if err := in.Draft.Validate(); err != nil {
			return Term{}, err
		}
	}
	located, err := s.repository.Term(ctx, in.ID)
	if err != nil {
		return Term{}, err
	}
	var stored Term
	err = s.repository.Within(ctx, located.TermBaseID, actor.ID, func(w Writer) error {
		current, err := w.Term(ctx, in.ID)
		if err != nil {
			return err
		}
		if in.Remove {
			if err = w.Remove(ctx, current); err != nil {
				return err
			}
			// The response reports the removed term itself, so the caller still sees which
			// entry is gone rather than an empty identifier.
			stored = current
			return w.Touch(ctx)
		}
		if current.Source != in.Draft.Source {
			// A renamed term starts a new natural group. Its old records are deleted in this
			// transaction; they are never rewritten into the new key as if they had always
			// carried the new text.
			if err = requireFreeSource(ctx, w, in.Draft.Source); err != nil {
				return err
			}
			if err = w.Remove(ctx, current); err != nil {
				return err
			}
			if stored, err = w.Add(ctx, in.Draft, actor.Name, current.SourceProjectName); err != nil {
				return err
			}
			return w.Touch(ctx)
		}
		next := current
		// A same-source edit appends the new text, tip and type; the natural key and
		// creation provenance of the group stay.
		next.Target, next.Tip, next.Type = in.Draft.Target, in.Draft.Tip, in.Draft.Type
		next.CreatorName = actor.Name
		if stored, err = w.Store(ctx, next); err != nil {
			return err
		}
		return w.Touch(ctx)
	})
	if err != nil {
		return Term{}, err
	}
	return stored, nil
}

// Merge is also the automation submission command; it consumes an already bound Writer. The
// writer's transaction already names the real actor who confirmed the proposals. Automated
// records keep "AI" as the display creator.
func Merge(ctx context.Context, w Writer, proposals []Draft, projectID int64) (MergeResult, error) {
	out := MergeResult{Added: []Term{}, Conflicts: []Conflict{}}
	if len(proposals) == 0 {
		return out, nil
	}
	name, err := w.SourceProjectName(ctx, projectID)
	if err != nil {
		return MergeResult{}, err
	}
	existing, err := w.All(ctx)
	if err != nil {
		return MergeResult{}, err
	}
	bySource := make(map[string]Term, len(existing))
	for _, term := range existing {
		bySource[term.Source] = term
	}
	for _, proposal := range proposals {
		if err = proposal.Validate(); err != nil {
			return MergeResult{}, err
		}
		if current, found := bySource[proposal.Source]; found {
			// An existing term is authoritative: it is never overwritten.
			if current.Target == proposal.Target {
				out.Existed++
			} else {
				out.Conflicts = append(out.Conflicts, Conflict{Source: proposal.Source, Existing: current.Target, Proposed: proposal.Target})
			}
			continue
		}
		added, err := w.Add(ctx, proposal, "AI", name)
		if err != nil {
			return MergeResult{}, err
		}
		// The batch's own additions join the map, so one proposal list cannot store the same
		// source twice under the bank's unique key.
		bySource[proposal.Source] = added
		out.Added = append(out.Added, added)
	}
	if len(out.Added) > 0 {
		// The whole batch is one logical revision of the shared bank.
		if err = w.Touch(ctx); err != nil {
			return MergeResult{}, err
		}
	}
	return out, nil
}
