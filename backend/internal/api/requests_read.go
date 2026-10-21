package api

import (
	"time"

	"github.com/gin-gonic/gin"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/iam"
)

type joinSettingsResponse struct {
	TeamID  int64  `json:"team_id,string"`
	Policy  string `json:"policy"`
	Version int64  `json:"version"`
}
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

// joinSettingsView publishes the team that owns the policy and its ordinary row version.
func joinSettingsView(value iam.JoinSettings) joinSettingsResponse {
	return joinSettingsResponse{TeamID: value.Scope.ID, Policy: value.Policy, Version: value.Version}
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

// registerRequestReads owns the request inbox, the team join preview and team request lists.
func (a *API) registerRequestReads(g *gin.RouterGroup) {
	g.GET("/me/membership-requests", a.respond(200, signedIn, a.listOwnRequests))
	g.GET("/teams/:id/join-info", a.respond(200, signedIn, a.readJoinInfo))
	g.GET("/teams/:id/join-settings", a.respond(200, a.authorizeRequestScope(iam.ReadProject, false), a.readJoinSettings))
	g.GET("/teams/:id/membership-requests", a.respond(200, a.authorizeRequestScope(iam.ManageMembers, false), a.listScopeRequests))
}

// readJoinSettings publishes the policy of the scope the entry authorized.
func (a *API) readJoinSettings(c *gin.Context) (any, error) {
	settings, err := a.Requests.Settings(c.Request.Context(), c.MustGet("requestScope").(iam.Scope))
	if err != nil {
		return nil, err
	}
	return joinSettingsView(settings), nil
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
	scope := c.MustGet("requestScope").(iam.Scope)
	return pageResponse(c, func(page biz.Page) (biz.PageResult[iam.MembershipRequest], error) {
		return a.Requests.ScopeRequests(c.Request.Context(), scope, page)
	}, requestView)
}

// Request endpoints always belong to teams; the resource resolver verifies the actual team.
func (a *API) authorizeRequestScope(permission string, publish bool) authorization {
	return func(c *gin.Context) error {
		scope, err := a.Access.Resolve(c.Request.Context(), iam.Resource{Kind: iam.ResourceTeam, ID: requestID(c.Param("id"))})
		if err != nil {
			return err
		}
		if permission != "" {
			if publish {
				capabilities, err := a.Access.Capability(c.Request.Context(), serverActor(c), scope, permission)
				if err != nil {
					return err
				}
				c.Set("requestCapabilities", capabilities)
			} else if err = a.Access.Authorize(c.Request.Context(), serverActor(c), scope, permission); err != nil {
				return err
			}
		}
		c.Set("requestScope", scope)
		return nil
	}
}
