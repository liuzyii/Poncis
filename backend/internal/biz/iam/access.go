package iam

import (
	"context"
	"errors"
	"slices"

	"poncis/backend/internal/biz"
)

const (
	ReadProject       = "project.read"
	ManageProject     = "project.manage"
	ManageMembers     = "members.manage"
	ReadFile          = "file.read"
	EditFile          = "file.edit"
	EditSource        = "source.edit"
	EditTranslation   = "translation.edit"
	EditCommentOwn    = "comment.edit_own"
	EditCommentOthers = "comment.edit_others"
	Select            = "translation.select"
	Prefill           = "translation.prefill"
	Export            = "file.export"
	CreateProject     = "project.create"
	ProjectAdminLevel = 400
)

var projectPermissions = []string{ReadProject, ManageProject, ManageMembers, ReadFile, EditFile, EditSource, EditTranslation, EditCommentOwn, EditCommentOthers, Select, Prefill, Export}
var teamPermissions = append([]string{CreateProject}, projectPermissions...)

type Scope struct {
	Kind string
	ID   int64
}
type ResourceKind string

const (
	ResourceSource      ResourceKind = "source"
	ResourceTeam        ResourceKind = "team"
	ResourceProject     ResourceKind = "project"
	ResourceTranslation ResourceKind = "translation"
	ResourceFile        ResourceKind = "file"
	ResourceFileVersion ResourceKind = "file_version"
	ResourceTarget      ResourceKind = "target"
	ResourceProjectSet  ResourceKind = "project_set"
	ResourceTermBase    ResourceKind = "term_base"
	ResourceTerm        ResourceKind = "term"
	ResourceRole        ResourceKind = "role"
)

type Resource struct {
	Kind ResourceKind
	ID   int64
}
type Grant struct {
	Exists      bool
	Active      bool
	Permissions []string
	Level       int
}
type GrantSnapshot struct {
	Direct Grant
	Team   Grant
}

type AccessRepository interface {
	Resolve(context.Context, Resource) (Scope, error)
	Grants(context.Context, int64, Scope) (GrantSnapshot, error)
}

type AccessService struct{ repository AccessRepository }

// Capability authorizes and publishes effective capabilities from the same snapshot, including
// inherited team permissions when no project override exists.
func (s *AccessService) Capability(ctx context.Context, actor biz.Actor, scope Scope, permission string) (Capabilities, error) {
	if err := scope.Validate(); err != nil {
		return Capabilities{}, err
	}
	if permission == "" {
		return Capabilities{}, &biz.Error{Code: biz.CodeForbidden, Message: "Permission denied"}
	}
	if actor.Admin {
		// An administrator holds the capabilities of the scope itself, without reading a role.
		return administratorCapabilities(scope), nil
	}
	grants, err := s.repository.Grants(ctx, actor.ID, scope)
	if err != nil {
		return Capabilities{}, err
	}
	capabilities, allowed := grants.capability(scope, permission)
	if !allowed {
		return Capabilities{}, &biz.Error{Code: biz.CodeForbidden, Message: "Permission denied"}
	}
	return capabilities, nil
}

func NewAccessService(repository AccessRepository) (*AccessService, error) {
	if repository == nil {
		return nil, errors.New("access service requires a repository")
	}
	return &AccessService{repository: repository}, nil
}

// Validate accepts the two scopes an editing resource can belong to. Identifiers arrive already
// checked at the HTTP boundary; this keeps the rule available to every caller.
func (s Scope) Validate() error {
	if (s.Kind != "team" && s.Kind != "project") || s.ID <= 0 {
		return &biz.Error{Code: biz.CodeInvalid, Message: "A valid resource scope is required"}
	}
	return nil
}

// Permissions derives project access from an active parent-team relation. A stored project override
// decides when present, including a revoked one; otherwise the team's project permissions apply.
func (g GrantSnapshot) Permissions(scope Scope) ([]string, int) {
	permissions, level := g.permissions(scope)
	return append([]string{}, permissions...), level
}

// permissions borrows immutable rules only for an internal decision.
func (g GrantSnapshot) permissions(scope Scope) ([]string, int) {
	if scope.Kind == "project" && (!g.Team.Exists || !g.Team.Active) {
		return []string{}, 0
	}
	if g.Direct.Exists {
		if !g.Direct.Active {
			return []string{}, 0
		}
		return g.Direct.Permissions, g.Direct.Level
	}
	if scope.Kind == "project" {
		permissions := []string{}
		for _, permission := range projectPermissions {
			if slices.Contains(g.Team.Permissions, permission) {
				permissions = append(permissions, permission)
			}
		}
		return permissions, g.Team.Level
	}
	return []string{}, 0
}

// Allows answers one capability from the same snapshot, respecting both membership states.
func (g GrantSnapshot) Allows(scope Scope, permission string) bool {
	permissions, _ := g.permissions(scope)
	return slices.Contains(permissions, permission)
}

// capability makes the decision and its published snapshot from one effective-permission pass.
// Only an allowed snapshot is copied; callers can never write through to a stored grant.
func (g GrantSnapshot) capability(scope Scope, permission string) (Capabilities, bool) {
	permissions, level := g.permissions(scope)
	if !slices.Contains(permissions, permission) {
		return Capabilities{}, false
	}
	return Capabilities{Permissions: append([]string{}, permissions...), ManagementLevel: level}, true
}

// Resolve reports the scope that really owns a resource, never a scope named by the request.
func (s *AccessService) Resolve(ctx context.Context, r Resource) (Scope, error) {
	return s.repository.Resolve(ctx, r)
}

// RequireTeamMember authorizes membership explicitly. A team scope needs the viewer's own active
// relation; a project scope is reachable through the active relation to its team. Optional project
// capabilities are checked against the very same snapshot, without a second role lookup.
func (s *AccessService) RequireTeamMember(ctx context.Context, actor biz.Actor, scope Scope, permission string) error {
	if err := scope.Validate(); err != nil {
		return err
	}
	if actor.Admin {
		return nil
	}
	grants, err := s.repository.Grants(ctx, actor.ID, scope)
	if err != nil {
		return err
	}
	switch scope.Kind {
	case "team":
		if grants.Direct.Exists && grants.Direct.Active {
			return nil
		}
	case "project":
		if !grants.Team.Exists || !grants.Team.Active {
			break
		}
		if grants.Direct.Exists && !grants.Direct.Active {
			break
		}
		if permission == "" || grants.Allows(scope, permission) {
			return nil
		}
	}
	return &biz.Error{Code: biz.CodeForbidden, Message: "Permission denied"}
}

// Authorize decides one request's capability from the server-authenticated actor. The HTTP entry
// calls it once; nothing below re-reads the account or its roles.
func (s *AccessService) Authorize(ctx context.Context, actor biz.Actor, scope Scope, permission string) error {
	_, err := s.Capability(ctx, actor, scope, permission)
	return err
}

// Permissions reports the capabilities and level of one scope for display and for callers that
// need the level rather than a single decision.
func (s *AccessService) Permissions(ctx context.Context, actor biz.Actor, scope Scope) ([]string, int, error) {
	if err := scope.Validate(); err != nil {
		return nil, 0, err
	}
	if actor.Admin {
		c := administratorCapabilities(scope)
		return c.Permissions, c.ManagementLevel, nil
	}
	grants, err := s.repository.Grants(ctx, actor.ID, scope)
	if err != nil {
		return nil, 0, err
	}
	permissions, level := grants.Permissions(scope)
	return permissions, level, nil
}

// DefaultPermissions publishes a copy; callers cannot mutate shared authorization rules.
func DefaultPermissions(kind string) []string {
	return append([]string{}, defaultPermissions(kind)...)
}
func defaultPermissions(kind string) []string {
	if kind == "team" {
		return teamPermissions
	}
	return projectPermissions
}
func administratorCapabilities(scope Scope) Capabilities {
	return Capabilities{Permissions: DefaultPermissions(scope.Kind), ManagementLevel: 1000}
}
