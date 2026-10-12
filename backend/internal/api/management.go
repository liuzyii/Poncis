package api

import (
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/iam"
)

type roleResponse struct {
	ID              int64    `json:"id,string"`
	Scope           string   `json:"scope"`
	TeamID          *int64   `json:"team_id,string"`
	ProjectID       *int64   `json:"project_id,string"`
	TemplateCode    *string  `json:"template_code"`
	Name            string   `json:"name"`
	Permissions     []string `json:"permissions"`
	ManagementLevel int      `json:"management_level"`
	Version         int64    `json:"version"`
}
type membershipResponse struct {
	ID        int64  `json:"id,string"`
	UserID    int64  `json:"user_id,string"`
	TeamID    *int64 `json:"team_id,string"`
	ProjectID *int64 `json:"project_id,string"`
	RoleID    int64  `json:"role_id,string"`
	Active    bool   `json:"active"`
	Version   int64  `json:"version"`
}
type memberProfileResponse struct {
	ID            int64  `json:"id,string"`
	Name          string `json:"name"`
	Email         string `json:"email"`
	Disabled      bool   `json:"disabled"`
	IsPlaceholder bool   `json:"is_placeholder"`
}
type contributorResponse struct {
	UserID        int64               `json:"user_id,string"`
	Name          string              `json:"name"`
	Email         string              `json:"email"`
	Disabled      bool                `json:"disabled"`
	IsPlaceholder bool                `json:"is_placeholder"`
	LastEditedAt  time.Time           `json:"last_edited_at"`
	RoleName      string              `json:"role_name"`
	TeamActive    bool                `json:"team_active"`
	Membership    *membershipResponse `json:"membership"`
}
type scopeAccessResponse struct {
	Permissions     []string            `json:"permissions"`
	ManagementLevel int                 `json:"management_level"`
	Membership      *membershipResponse `json:"membership"`
}

type createRoleRequest struct {
	Name            string   `json:"name"`
	Permissions     []string `json:"permissions"`
	ManagementLevel int      `json:"management_level"`
}
type editRoleRequest struct {
	Name            *string   `json:"name"`
	Permissions     *[]string `json:"permissions"`
	ManagementLevel *int      `json:"management_level"`
	ExpectedVersion *int64    `json:"expected_version"`
}
type memberRequest struct {
	UserID          int64  `json:"user_id,string"`
	RoleID          int64  `json:"role_id,string"`
	Active          *bool  `json:"active"`
	ExpectedVersion *int64 `json:"expected_version"`
}
type leaveRequest struct {
	ExpectedVersion *int64 `json:"expected_version"`
}

// registerManagementWrites owns the write endpoints of both management scopes. A removed role keeps
// the status it always answered with, so its body stays empty.
func (a *API) registerManagementWrites(g *gin.RouterGroup) {
	for _, kind := range []string{"team", "project"} {
		prefix := "/" + kind + "s/:id"
		g.POST(prefix+"/roles", a.respond(201, a.createScopeRole))
		g.PUT(prefix+"/members", a.respond(200, a.putScopeMember))
		g.POST(prefix+"/leave", a.respond(204, a.leaveScope))
	}
	g.PATCH("/roles/:id", a.respond(200, a.editScopeRole))
	g.DELETE("/roles/:id", a.respond(204, a.editScopeRole))
}

// createScopeRole stores one role of the resolved scope with the capabilities the entry published.
func (a *API) createScopeRole(c *gin.Context) (any, error) {
	in, err := decode[createRoleRequest](c)
	if err != nil {
		return nil, err
	}
	role, err := a.ManagementCommands.CreateRole(c.Request.Context(), a.managementScope(c), a.managementCapabilities(c), iam.RoleDraft{
		Name:            in.Name,
		Permissions:     in.Permissions,
		ManagementLevel: in.ManagementLevel,
	})
	if err != nil {
		return nil, err
	}
	return roleView(role), nil
}

// editScopeRole changes a role with PATCH and removes it with DELETE; both need the stored version,
// and only PATCH carries fields to change.
func (a *API) editScopeRole(c *gin.Context) (any, error) {
	in, err := decode[editRoleRequest](c)
	if err != nil {
		return nil, err
	}
	expected, err := requiredVersion(in.ExpectedVersion, false)
	if err != nil {
		return nil, err
	}
	role, err := a.ManagementCommands.EditRole(c.Request.Context(), serverActor(c), a.managementScope(c), a.managementCapabilities(c), iam.RoleEditCommand{
		ID:              requestID(c.Param("id")),
		Name:            in.Name,
		Permissions:     in.Permissions,
		ManagementLevel: in.ManagementLevel,
		ExpectedVersion: expected,
		Remove:          c.Request.Method == http.MethodDelete,
	})
	if err != nil {
		return nil, err
	}
	return roleView(role), nil
}

// putScopeMember assigns one account to one role of the resolved scope. An absent version means a
// new relation; an existing one must name the version it replaces.
func (a *API) putScopeMember(c *gin.Context) (any, error) {
	in, err := decode[memberRequest](c)
	if err != nil {
		return nil, err
	}
	if err = requireID(in.UserID); err != nil {
		return nil, err
	}
	if err = requireID(in.RoleID); err != nil {
		return nil, err
	}
	expected, err := requiredVersion(in.ExpectedVersion, true)
	if err != nil {
		return nil, err
	}
	member, err := a.ManagementCommands.PutMember(c.Request.Context(), serverActor(c), a.managementScope(c), a.managementCapabilities(c), iam.MemberCommand{
		UserID:          in.UserID,
		RoleID:          in.RoleID,
		Active:          in.Active,
		ExpectedVersion: expected,
	})
	if err != nil {
		return nil, err
	}
	return membershipView(member), nil
}

// leaveScope ends the caller's own membership of the resolved scope. The entry only proves the
// caller is signed in and the scope is real; the business decides who may leave.
func (a *API) leaveScope(c *gin.Context) (any, error) {
	in, err := decode[leaveRequest](c)
	if err != nil {
		return nil, err
	}
	expected, err := requiredVersion(in.ExpectedVersion, false)
	if err != nil {
		return nil, err
	}
	return nil, a.ManagementCommands.Leave(c.Request.Context(), serverActor(c), a.managementScope(c), expected)
}

// managementCapabilities is the capability decision the entry already made for this request.
func (a *API) managementCapabilities(c *gin.Context) iam.Capabilities {
	return c.MustGet("managementCapabilities").(iam.Capabilities)
}

// roleView publishes the business scope as the two optional parent columns of the existing
// protocol: exactly the parent the scope belongs to is set, and the template code stays optional.
func roleView(value iam.Role) roleResponse {
	response := roleResponse{
		ID:              value.ID,
		Scope:           value.Scope.Kind,
		TemplateCode:    value.TemplateCode,
		Name:            value.Name,
		Permissions:     append([]string{}, value.Permissions...),
		ManagementLevel: value.ManagementLevel,
		Version:         value.Version,
	}
	parent := value.Scope.ID
	switch value.Scope.Kind {
	case "team":
		response.TeamID = &parent
	case "project":
		response.ProjectID = &parent
	}
	return response
}

// membershipView publishes one membership the same way, with a non-nil array-free shape.
func membershipView(value iam.Membership) membershipResponse {
	response := membershipResponse{
		ID:      value.ID,
		UserID:  value.UserID,
		RoleID:  value.RoleID,
		Active:  value.Active,
		Version: value.Version,
	}
	parent := value.Scope.ID
	switch value.Scope.Kind {
	case "team":
		response.TeamID = &parent
	case "project":
		response.ProjectID = &parent
	}
	return response
}

// scopeAccessView publishes the already authorized capabilities and the viewer's own membership,
// which is genuinely absent when the scope is reached through a team.
func scopeAccessView(value iam.ScopeAccess) scopeAccessResponse {
	response := scopeAccessResponse{
		Permissions:     append([]string{}, value.Capabilities.Permissions...),
		ManagementLevel: value.Capabilities.ManagementLevel,
	}
	if value.Membership != nil {
		member := membershipView(*value.Membership)
		response.Membership = &member
	}
	return response
}

// registerManagementReads owns the read endpoints of both management scopes.
func (a *API) registerManagementReads(g *gin.RouterGroup) {
	for _, kind := range []string{"team", "project"} {
		prefix := "/" + kind + "s/:id"
		g.GET(prefix+"/roles", a.respond(200, a.listScopeRoles))
		g.GET(prefix+"/members", a.respond(200, a.listScopeMembers))
		g.GET(prefix+"/member-profiles", a.respond(200, a.listMemberProfiles))
		g.GET(prefix+"/access", a.respond(200, a.readScopeAccess))
	}
	g.GET("/projects/:id/contributors", a.respond(200, a.listContributors))
}

// managementScope is the real scope the entry resolved and authorized.
func (a *API) managementScope(c *gin.Context) iam.Scope {
	return c.MustGet("managementScope").(iam.Scope)
}

func (a *API) listScopeRoles(c *gin.Context) (any, error) {
	roles, err := a.Management.Roles(c.Request.Context(), a.managementScope(c))
	if err != nil {
		return nil, err
	}
	return mapItems(roles, roleView), nil
}

func (a *API) listScopeMembers(c *gin.Context) (any, error) {
	scope := a.managementScope(c)
	return pageResponse(c, func(page biz.Page) (biz.PageResult[iam.Membership], error) {
		return a.Management.Members(c.Request.Context(), scope, page)
	}, membershipView)
}

func (a *API) listMemberProfiles(c *gin.Context) (any, error) {
	profiles, err := a.Management.Profiles(c.Request.Context(), a.managementScope(c))
	if err != nil {
		return nil, err
	}
	out := make([]memberProfileResponse, 0, len(profiles))
	for _, profile := range profiles {
		out = append(out, memberProfileResponse{
			ID:            profile.ID,
			Name:          profile.Name,
			Email:         profile.Email,
			Disabled:      profile.Disabled,
			IsPlaceholder: profile.IsPlaceholder,
		})
	}
	return out, nil
}

func (a *API) listContributors(c *gin.Context) (any, error) {
	values, err := a.Management.Contributors(c.Request.Context(), a.managementScope(c))
	if err != nil {
		return nil, err
	}
	return mapItems(values, func(value iam.Contributor) contributorResponse {
		response := contributorResponse{
			UserID: value.UserID, Name: value.Name, Email: value.Email, Disabled: value.Disabled,
			IsPlaceholder: value.IsPlaceholder, LastEditedAt: value.LastEditedAt,
			RoleName: value.RoleName, TeamActive: value.TeamActive,
		}
		if value.Membership != nil {
			member := membershipView(*value.Membership)
			response.Membership = &member
		}
		return response
	}), nil
}

// readScopeAccess publishes what the entry already authorized: the capabilities it bound, and only
// the viewer's own membership row.
func (a *API) readScopeAccess(c *gin.Context) (any, error) {
	capabilities := c.MustGet("managementCapabilities").(iam.Capabilities)
	access, err := a.Management.Access(c.Request.Context(), a.managementScope(c), serverActor(c).ID, capabilities)
	if err != nil {
		return nil, err
	}
	return scopeAccessView(access), nil
}

// authorizeManagement declares the entry policy of the management routes. The route names the
// resource, one resolution yields the real scope, and the capability the route needs decides:
// reading needs project reading, writing needs member management. The access route publishes the
// effective capabilities of that very same decision, so no second snapshot is taken. Leaving needs
// only a signed-in identity and a real scope, because the business decides who may leave.
func (a *API) authorizeManagement(c *gin.Context) (bool, error) {
	route := c.Request.Method + " " + c.FullPath()
	var resource iam.Resource
	permission := ""
	publish := false
	switch route {
	case "GET /api/teams/:id/roles", "GET /api/teams/:id/members", "GET /api/teams/:id/member-profiles":
		resource, permission = iam.Resource{Kind: iam.ResourceTeam, ID: requestID(c.Param("id"))}, iam.ReadProject
	case "GET /api/teams/:id/access":
		resource, permission, publish = iam.Resource{Kind: iam.ResourceTeam, ID: requestID(c.Param("id"))}, iam.ReadProject, true
	case "POST /api/teams/:id/roles", "PUT /api/teams/:id/members":
		resource, permission, publish = iam.Resource{Kind: iam.ResourceTeam, ID: requestID(c.Param("id"))}, iam.ManageMembers, true
	case "POST /api/teams/:id/leave":
		resource = iam.Resource{Kind: iam.ResourceTeam, ID: requestID(c.Param("id"))}
	case "GET /api/projects/:id/roles", "GET /api/projects/:id/members", "GET /api/projects/:id/member-profiles", "GET /api/projects/:id/contributors":
		resource, permission = iam.Resource{Kind: iam.ResourceProject, ID: requestID(c.Param("id"))}, iam.ReadProject
	case "GET /api/projects/:id/access":
		resource, permission, publish = iam.Resource{Kind: iam.ResourceProject, ID: requestID(c.Param("id"))}, iam.ReadProject, true
	case "POST /api/projects/:id/roles", "PUT /api/projects/:id/members":
		resource, permission, publish = iam.Resource{Kind: iam.ResourceProject, ID: requestID(c.Param("id"))}, iam.ManageMembers, true
	case "POST /api/projects/:id/leave":
		resource = iam.Resource{Kind: iam.ResourceProject, ID: requestID(c.Param("id"))}
	case "PATCH /api/roles/:id", "DELETE /api/roles/:id":
		// The role itself names its scope; nothing about it is taken from the request body.
		resource, permission, publish = iam.Resource{Kind: iam.ResourceRole, ID: requestID(c.Param("id"))}, iam.ManageMembers, true
	default:
		return false, nil
	}
	scope, err := a.Access.Resolve(c.Request.Context(), resource)
	if err != nil {
		return true, err
	}
	c.Set("managementScope", scope)
	if permission == "" {
		return true, nil
	}
	actor := serverActor(c)
	if publish {
		capabilities, err := a.Access.Capability(c.Request.Context(), actor, scope, permission)
		if err != nil {
			return true, err
		}
		c.Set("managementCapabilities", capabilities)
		return true, nil
	}
	return true, a.Access.Authorize(c.Request.Context(), actor, scope, permission)
}
