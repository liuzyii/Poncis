package api

import (
	"time"

	"github.com/gin-gonic/gin"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/iam"
)

type joinInfoResponse struct {
	ID     int64  `json:"id,string"`
	Kind   string `json:"kind"`
	Name   string `json:"name"`
	Policy string `json:"policy"`
}
type joinResultResponse struct {
	Joined  bool                       `json:"joined"`
	Request *membershipRequestResponse `json:"request,omitempty"`
}
type membershipRequestResponse struct {
	ID          int64      `json:"id,string"`
	Kind        string     `json:"kind"`
	TeamID      int64      `json:"team_id,string"`
	UserID      int64      `json:"user_id,string"`
	CreatedBy   int64      `json:"created_by,string"`
	RoleID      *int64     `json:"role_id,string"`
	Status      string     `json:"status"`
	Version     int64      `json:"version"`
	CreatedAt   time.Time  `json:"created_at"`
	ExpiresAt   time.Time  `json:"expires_at"`
	DecidedAt   *time.Time `json:"decided_at"`
	UserName    string     `json:"user_name"`
	CreatorName string     `json:"creator_name"`
	ScopeName   string     `json:"scope_name"`
	RoleName    *string    `json:"role_name"`
}

func joinInfoView(value iam.JoinInfo) joinInfoResponse {
	return joinInfoResponse{ID: value.ID, Kind: value.Kind, Name: value.Name, Policy: value.Policy}
}

// joinResultView distinguishes an immediate join from a pending application.
func joinResultView(value iam.JoinResult) joinResultResponse {
	out := joinResultResponse{Joined: value.Joined}
	if value.Request != nil {
		request := requestView(*value.Request)
		out.Request = &request
	}
	return out
}

// requestView publishes the required team, keeping the decision time and role columns absent when
// they are absent. The creator name is the creator's current account name, not a stored snapshot.
func requestView(value iam.MembershipRequest) membershipRequestResponse {
	response := membershipRequestResponse{
		ID:          value.ID,
		Kind:        value.Kind,
		TeamID:      value.Scope.ID,
		UserID:      value.UserID,
		CreatedBy:   value.CreatedBy,
		RoleID:      value.RoleID,
		Status:      value.Status,
		Version:     value.Version,
		CreatedAt:   value.CreatedAt,
		ExpiresAt:   value.ExpiresAt,
		DecidedAt:   value.DecidedAt,
		UserName:    value.UserName,
		CreatorName: value.CreatorName,
		ScopeName:   value.ScopeName,
		RoleName:    value.RoleName,
	}
	return response
}

// registerMembershipRequests owns team joining and the caller's request inbox.
func (a *API) registerMembershipRequests(g *gin.RouterGroup) {
	g.GET("/me/membership-requests", a.respond(200, signedIn, a.listOwnRequests))
	g.GET("/teams/:id/join-info", a.respond(200, signedIn, a.readJoinInfo))
	g.GET("/teams/:id/membership-requests", a.respond(200, a.requirePermission(iam.ResourceTeam, iam.ManageMembers), a.listScopeRequests))
	g.POST("/teams/:id/invitations", a.respond(201, a.requirePermission(iam.ResourceTeam, iam.ManageMembers), a.createInvitation))
	g.POST("/teams/:id/applications", a.respond(201, a.resolveScope(iam.ResourceTeam), a.createApplication))
	g.POST("/membership-requests/:id/decision", a.respond(200, signedIn, a.decideMembershipRequest))
}

// readJoinInfo is available to signed-in accounts before they join a team.
func (a *API) readJoinInfo(c *gin.Context) (any, error) {
	info, err := a.Requests.JoinInfo(c.Request.Context(), iam.Scope{Kind: "team", ID: requestID(c.Param("id"))})
	if err != nil {
		return nil, err
	}
	return joinInfoView(info), nil
}

// listOwnRequests pages the caller's own requests; the viewer is always the session identity.
func (a *API) listOwnRequests(c *gin.Context) (any, error) {
	return pageResponse(c, func(page biz.Page) (biz.PageResult[iam.MembershipRequest], error) {
		return a.Requests.Inbox(c.Request.Context(), serverActor(c), page)
	}, requestView)
}

// listScopeRequests pages every request of the scope the entry authorized.
func (a *API) listScopeRequests(c *gin.Context) (any, error) {
	scope := authorizedScope(c).Scope
	return pageResponse(c, func(page biz.Page) (biz.PageResult[iam.MembershipRequest], error) {
		return a.Requests.ScopeRequests(c.Request.Context(), scope, page)
	}, requestView)
}

// createInvitation stores one invitation with the capabilities the entry decided.
func (a *API) createInvitation(c *gin.Context) (any, error) {
	in, err := decode[struct {
		Account string `json:"account"`
		RoleID  int64  `json:"role_id,string"`
	}](c)
	if err != nil {
		return nil, err
	}
	if err = requireID(in.RoleID); err != nil {
		return nil, err
	}
	userID, err := a.Requests.ResolveInvitee(c.Request.Context(), in.Account)
	if err != nil {
		return nil, err
	}
	authority := authorizedScope(c)
	request, err := a.RequestCommands.Invite(c.Request.Context(), serverActor(c), authority.Scope, authority.Capabilities, iam.InvitationCommand{
		UserID: userID,
		RoleID: in.RoleID,
	})
	if err != nil {
		return nil, err
	}
	return requestView(request), nil
}

// createApplication stores the caller's own application. The body carries nothing, and it is still
// decoded strictly so an unknown field is refused; the command checks the host's policy.
func (a *API) createApplication(c *gin.Context) (any, error) {
	if _, err := decode[struct{}](c); err != nil {
		return nil, err
	}
	result, err := a.RequestCommands.Apply(c.Request.Context(), serverActor(c), authorizedScope(c).Scope)
	if err != nil {
		return nil, err
	}
	return joinResultView(result), nil
}

// A decision's authority depends on its stored kind and recipient, so resolve it
// alongside its command instead of passing a parsed command through Gin context.
func (a *API) decideMembershipRequest(c *gin.Context) (any, error) {
	in, err := decode[struct {
		Decision        string `json:"decision"`
		ExpectedVersion *int64 `json:"expected_version"`
	}](c)
	if err != nil {
		return nil, err
	}
	expected, err := requiredVersion(in.ExpectedVersion, false)
	if err != nil {
		return nil, err
	}
	id := requestID(c.Param("id"))
	current, err := a.Requests.Request(c.Request.Context(), id)
	if err != nil {
		return nil, err
	}
	viewer := serverActor(c)
	needsManagement, err := iam.DecisionNeedsManagement(viewer, current, in.Decision)
	if err != nil {
		return nil, err
	}
	capabilities := iam.Capabilities{}
	if needsManagement {
		capabilities, err = a.Access.Capability(c.Request.Context(), viewer, current.Scope, iam.ManageMembers)
		if err != nil {
			return nil, err
		}
	}
	request, err := a.RequestCommands.Decide(c.Request.Context(), viewer, current.Scope, capabilities, iam.RequestDecision{
		ID: id, Decision: in.Decision, ExpectedVersion: expected,
	})
	if err != nil {
		return nil, err
	}
	return requestView(request), nil
}
