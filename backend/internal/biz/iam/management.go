package iam

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"poncis/backend/internal/biz"
)

type Role struct {
	ID              int64
	Scope           Scope
	TemplateCode    *string
	Name            string
	Permissions     []string
	ManagementLevel int
	Version         int64
}
type Membership struct {
	ID      int64
	UserID  int64
	RoleID  int64
	Scope   Scope
	Active  bool
	Version int64
}
type MemberProfile struct {
	ID            int64
	Name          string
	Email         string
	Disabled      bool
	IsPlaceholder bool
}

// Contributor is an edit fact with public account fields and current role context. The optional
// project relation is kept even when inactive; being listed never grants project access.
type Contributor struct {
	UserID        int64
	Name          string
	Email         string
	Disabled      bool
	IsPlaceholder bool
	LastEditedAt  time.Time
	RoleName      string
	TeamActive    bool
	Membership    *Membership
}
type Capabilities struct {
	Permissions     []string
	ManagementLevel int
}
type ScopeAccess struct {
	Capabilities Capabilities
	Membership   *Membership
}
type ManagementReader interface {
	Roles(context.Context, Scope) ([]Role, error)
	Members(context.Context, Scope, biz.Page) ([]Membership, error)
	OwnMembership(context.Context, Scope, int64) (*Membership, error)
	Profiles(context.Context, Scope) ([]MemberProfile, error)
	Contributors(context.Context, int64) ([]Contributor, error)
}
type ManagementService struct{ reader ManagementReader }

type RoleDraft struct {
	Name            string
	Permissions     []string
	ManagementLevel int
}
type RoleEditCommand struct {
	ID              int64
	Name            *string
	Permissions     *[]string
	ManagementLevel *int
	ExpectedVersion int64
	Remove          bool
}
type MemberCommand struct {
	UserID          int64
	RoleID          int64
	Active          *bool
	ExpectedVersion int64
}
type ManagementWriter interface {
	Scope() Scope
	Role(context.Context, int64) (Role, error)
	Member(context.Context, int64) (*Membership, error)
	User(context.Context, int64) (MembershipSubject, error)
	RoleInUse(context.Context, int64) (bool, error)
	PendingRoleRequests(context.Context, int64) (bool, error)
	OwnsChapter(context.Context, int64) (bool, error)
	CreateRole(context.Context, RoleDraft) (Role, error)
	StoreRole(context.Context, Role) (Role, error)
	DeleteRole(context.Context, Role) error
	StoreMember(context.Context, int64, int64, bool, *Membership) (Membership, error)
	Deactivate(context.Context, Membership) error
	Notify(context.Context, int64, string) error
}
type ManagementCommands interface {
	WithinScope(context.Context, Scope, func(ManagementWriter) error) error
}
type CommandService struct{ repository ManagementCommands }

func NewCommandService(repository ManagementCommands) (*CommandService, error) {
	if repository == nil {
		return nil, errors.New("management commands require a repository")
	}
	return &CommandService{repository: repository}, nil
}

// Validate applies the stored role rules against what the entry already authorized: a name is
// required, the level must stay below the caller's, and a permission can only be granted when the
// scope's standard set contains it and the caller holds it too.
func (d RoleDraft) Validate(scope Scope, capabilities Capabilities) error {
	if strings.TrimSpace(d.Name) == "" || utf8.RuneCountInString(d.Name) > 100 || d.ManagementLevel < 0 || d.ManagementLevel >= capabilities.ManagementLevel {
		return &biz.Error{Code: biz.CodeInvalid, Message: "Role must have a name and a lower management level"}
	}
	allowed := defaultPermissions(scope.Kind)
	for _, permission := range d.Permissions {
		if !slices.Contains(allowed, permission) || !slices.Contains(capabilities.Permissions, permission) {
			return &biz.Error{Code: biz.CodeForbidden, Message: "Permission denied"}
		}
	}
	return nil
}

// Normalized sorts and deduplicates the permissions and never returns a nil list. The name itself
// is kept exactly as written.
func (d RoleDraft) Normalized() RoleDraft {
	normalized := d
	permissions := append([]string{}, d.Permissions...)
	slices.Sort(permissions)
	normalized.Permissions = slices.Compact(permissions)
	return normalized
}

// CreateRole stores one role of the scope with its permissions in one transaction.
func (s *CommandService) CreateRole(ctx context.Context, scope Scope, capabilities Capabilities, in RoleDraft) (Role, error) {
	if err := scope.Validate(); err != nil {
		return Role{}, err
	}
	if err := in.Validate(scope, capabilities); err != nil {
		return Role{}, err
	}
	var created Role
	err := s.repository.WithinScope(ctx, scope, func(w ManagementWriter) error {
		role, err := w.CreateRole(ctx, in.Normalized())
		if err != nil {
			return err
		}
		created = role
		return nil
	})
	if err != nil {
		return Role{}, err
	}
	return created, nil
}

// EditRole changes or removes one role. The scope comes from the entry's resolution of the role, the
// stored row is locked again inside the transaction, and system templates plus the caller's own
// management role are protected. A removed role is reported as it was.
func (s *CommandService) EditRole(ctx context.Context, actor biz.Actor, scope Scope, capabilities Capabilities, in RoleEditCommand) (Role, error) {
	if err := scope.Validate(); err != nil {
		return Role{}, err
	}
	if in.ExpectedVersion < 1 {
		return Role{}, &biz.Error{Code: biz.CodeInvalid, Message: "expected_version required"}
	}
	var stored Role
	err := s.repository.WithinScope(ctx, scope, func(w ManagementWriter) error {
		current, err := w.Role(ctx, in.ID)
		if err != nil {
			return err
		}
		if current.Version != in.ExpectedVersion {
			return &biz.Error{Code: biz.CodeConflict, Message: "Role version changed"}
		}
		if current.TemplateCode != nil {
			return &biz.Error{Code: biz.CodeConflict, Message: "System roles cannot be changed or deleted"}
		}
		if current.ManagementLevel >= capabilities.ManagementLevel {
			return &biz.Error{Code: biz.CodeForbidden, Message: "Permission denied"}
		}
		// Nobody edits the role that carries their own management authority.
		held, err := w.Member(ctx, actor.ID)
		if err != nil {
			return err
		}
		if held != nil && held.Active && held.RoleID == current.ID {
			return &biz.Error{Code: biz.CodeConflict, Message: "Cannot change your own management role"}
		}
		if in.Remove {
			used, err := w.RoleInUse(ctx, current.ID)
			if err != nil {
				return err
			}
			if used {
				return &biz.Error{Code: biz.CodeConflict, Message: "Role still has members"}
			}
			pending, err := w.PendingRoleRequests(ctx, current.ID)
			if err != nil {
				return err
			}
			if pending {
				return &biz.Error{Code: biz.CodeConflict, Message: "Role is used by a pending request"}
			}
			if err = w.DeleteRole(ctx, current); err != nil {
				return err
			}
			stored = current
			return nil
		}
		draft := RoleDraft{Name: current.Name, Permissions: current.Permissions, ManagementLevel: current.ManagementLevel}
		if in.Name != nil {
			draft.Name = *in.Name
		}
		if in.Permissions != nil {
			draft.Permissions = *in.Permissions
		}
		if in.ManagementLevel != nil {
			draft.ManagementLevel = *in.ManagementLevel
		}
		if err = draft.Validate(scope, capabilities); err != nil {
			return err
		}
		next := current
		next.Name = draft.Name
		next.Permissions = draft.Normalized().Permissions
		next.ManagementLevel = draft.ManagementLevel
		if stored, err = w.StoreRole(ctx, next); err != nil {
			return err
		}
		if scope.Kind == "project" {
			// A project role change is visible to that project's readers; a team role is not.
			return w.Notify(ctx, stored.ID, "role")
		}
		return nil
	})
	if err != nil {
		return Role{}, err
	}
	return stored, nil
}

// PutMember assigns one account to one role of the scope, creating the relation or updating the
// existing one. Only an active membership requires an eligible account; removing an existing
// relation remains available when the account cannot sign in. The entry already authorized the caller.
func (s *CommandService) PutMember(ctx context.Context, actor biz.Actor, scope Scope, capabilities Capabilities, in MemberCommand) (Membership, error) {
	if err := scope.Validate(); err != nil {
		return Membership{}, err
	}
	if in.ExpectedVersion < 0 {
		return Membership{}, &biz.Error{Code: biz.CodeInvalid, Message: "expected_version required"}
	}
	var stored Membership
	err := s.repository.WithinScope(ctx, scope, func(w ManagementWriter) error {
		target, err := w.Role(ctx, in.RoleID)
		if err != nil {
			return err
		}
		if in.UserID == actor.ID {
			return &biz.Error{Code: biz.CodeConflict, Message: "Cannot change your own role or membership"}
		}
		active := in.Active == nil || *in.Active
		if err := capabilities.ValidateGrant(target, active); err != nil {
			return err
		}
		current, err := w.Member(ctx, in.UserID)
		if err != nil {
			return err
		}
		if (current == nil && in.ExpectedVersion != 0) || (current != nil && current.Version != in.ExpectedVersion) {
			return &biz.Error{Code: biz.CodeConflict, Message: "Membership version changed"}
		}
		if !active && current == nil {
			return &biz.Error{Code: biz.CodeNotFound, Message: "Membership not found"}
		}
		if current != nil {
			previous := target
			if current.RoleID != target.ID {
				previous, err = w.Role(ctx, current.RoleID)
				if err != nil {
					return err
				}
			}
			if previous.TemplateCode != nil && *previous.TemplateCode == "creator" {
				return &biz.Error{Code: biz.CodeConflict, Message: "Cannot remove or change the creator"}
			}
			if previous.ManagementLevel >= capabilities.ManagementLevel {
				return &biz.Error{Code: biz.CodeForbidden, Message: "Permission denied"}
			}
		}
		account, err := w.User(ctx, in.UserID)
		if err != nil {
			return err
		}
		if active && !account.Eligible() {
			return &biz.Error{Code: biz.CodeInvalid, Message: "This account cannot be an active member"}
		}
		stored, err = w.StoreMember(ctx, in.UserID, in.RoleID, active, current)
		if err != nil {
			return err
		}
		if scope.Kind == "project" {
			return w.Notify(ctx, stored.ID, "membership")
		}
		return nil
	})
	if err != nil {
		return Membership{}, err
	}
	return stored, nil
}

// Leave deactivates the caller's own membership. The creator cannot leave, and a team creator is
// refused while any project of that team still depends on them.
func (s *CommandService) Leave(ctx context.Context, actor biz.Actor, scope Scope, expected int64) error {
	if err := scope.Validate(); err != nil {
		return err
	}
	if expected < 1 {
		return &biz.Error{Code: biz.CodeInvalid, Message: "expected_version is required"}
	}
	return s.repository.WithinScope(ctx, scope, func(w ManagementWriter) error {
		member, err := w.Member(ctx, actor.ID)
		if err != nil {
			return err
		}
		if member == nil || !member.Active {
			return &biz.Error{Code: biz.CodeNotFound, Message: "Resource not found"}
		}
		if member.Version != expected {
			return &biz.Error{Code: biz.CodeConflict, Message: "Membership version changed"}
		}
		role, err := w.Role(ctx, member.RoleID)
		if err != nil {
			return err
		}
		if role.TemplateCode != nil && *role.TemplateCode == "creator" {
			return &biz.Error{Code: biz.CodeConflict, Message: "The creator cannot leave"}
		}
		if scope.Kind == "team" {
			owns, err := w.OwnsChapter(ctx, actor.ID)
			if err != nil {
				return err
			}
			if owns {
				return &biz.Error{Code: biz.CodeConflict, Message: "The creator of a chapter in this team cannot leave"}
			}
		}
		if err = w.Deactivate(ctx, *member); err != nil {
			return err
		}
		if scope.Kind == "project" {
			return w.Notify(ctx, member.ID, "membership")
		}
		return nil
	})
}

func NewManagementService(reader ManagementReader) (*ManagementService, error) {
	if reader == nil {
		return nil, errors.New("management service requires a repository")
	}
	return &ManagementService{reader: reader}, nil
}

// Roles lists the roles of one scope, lowest management level first.
func (s *ManagementService) Roles(ctx context.Context, scope Scope) ([]Role, error) {
	if err := scope.Validate(); err != nil {
		return nil, err
	}
	return s.reader.Roles(ctx, scope)
}

// Members pages the memberships of one scope by ascending identifier. One record beyond the page is
// requested so the caller can decide whether a next cursor exists.
func (s *ManagementService) Members(ctx context.Context, scope Scope, page biz.Page) (biz.PageResult[Membership], error) {
	if err := scope.Validate(); err != nil {
		return biz.PageResult[Membership]{}, err
	}
	if err := page.Validate(); err != nil {
		return biz.PageResult[Membership]{}, err
	}
	members, err := s.reader.Members(ctx, scope, biz.Page{After: page.After, Limit: page.Limit + 1})
	if err != nil {
		return biz.PageResult[Membership]{}, err
	}
	return biz.FinishPage(members, page, func(member Membership) int64 { return member.ID }), nil
}

// Profiles lists the public account fields of every member of one scope, revoked members included.
func (s *ManagementService) Profiles(ctx context.Context, scope Scope) ([]MemberProfile, error) {
	if err := scope.Validate(); err != nil {
		return nil, err
	}
	return s.reader.Profiles(ctx, scope)
}

// Contributors lists accounts in one project's edit ledger, independently of current membership.
// The API already authorized reading the project; this validates only the requested scope.
func (s *ManagementService) Contributors(ctx context.Context, scope Scope) ([]Contributor, error) {
	if err := scope.Validate(); err != nil {
		return nil, err
	}
	if scope.Kind != "project" {
		return nil, &biz.Error{Code: biz.CodeInvalid, Message: "Contributors require a project"}
	}
	values, err := s.reader.Contributors(ctx, scope.ID)
	if err != nil {
		return nil, err
	}
	if values == nil {
		return []Contributor{}, nil
	}
	return values, nil
}

// Access publishes what the entry already authorized: the capabilities are the ones the entry
// decided with, and only the viewer's own membership row is read, so no role is read again.
func (s *ManagementService) Access(ctx context.Context, scope Scope, viewer int64, capabilities Capabilities) (ScopeAccess, error) {
	if err := scope.Validate(); err != nil {
		return ScopeAccess{}, err
	}
	membership, err := s.reader.OwnMembership(ctx, scope, viewer)
	if err != nil {
		return ScopeAccess{}, err
	}
	permissions := append([]string{}, capabilities.Permissions...)
	return ScopeAccess{
		Capabilities: Capabilities{Permissions: permissions, ManagementLevel: capabilities.ManagementLevel},
		Membership:   membership,
	}, nil
}

// ValidateGrant keeps one role-grant rule for invitations and direct membership changes.
// Deactivating a member does not grant permissions, but still requires a lower, non-creator role.
func (c Capabilities) ValidateGrant(role Role, active bool) error {
	if role.TemplateCode != nil && *role.TemplateCode == "creator" {
		return &biz.Error{Code: biz.CodeConflict, Message: "The creator role cannot be granted"}
	}
	if role.ManagementLevel >= c.ManagementLevel {
		return &biz.Error{Code: biz.CodeForbidden, Message: "Permission denied"}
	}
	if active {
		for _, permission := range role.Permissions {
			if !slices.Contains(c.Permissions, permission) {
				return &biz.Error{Code: biz.CodeForbidden, Message: "Permission denied"}
			}
		}
	}
	return nil
}
