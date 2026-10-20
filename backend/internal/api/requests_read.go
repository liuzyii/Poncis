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

// joinSettingsView publishes the team that owns the setting. The version is the team row's own
// version; a missing policy row is the documented closed state at version zero.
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
	g.GET("/me/membership-requests", a.respond(200, a.listOwnRequests))
	g.GET("/teams/:id/join-info", a.respond(200, a.readJoinInfo))
	g.GET("/teams/:id/join-settings", a.respond(200, a.readJoinSettings))
	g.GET("/teams/:id/membership-requests", a.respond(200, a.listScopeRequests))
}

// readJoinSettings publishes the policy of the scope the entry authorized.
func (a *API) readJoinSettings(c *gin.Context) (any, error) {
	settings, err := a.Requests.Settings(c.Request.Context(), c.MustGet("requestScope").(iam.Scope))
	if err != nil {
		return nil, err
	}
	return joinSettingsView(settings), nil
}

// readJoinInfo publishes the preview of the host the entry already resolved and approved.
func (a *API) readJoinInfo(c *gin.Context) (any, error) {
	info, err := a.Requests.Info(c.Request.Context(), c.MustGet("joinHost").(iam.JoinHost))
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

// authorizeRequestReads declares the entry policy of the migrated request reads. The inbox is only
// ever the caller's own. A team join preview needs the real host. Settings need project reading,
// team request lists need member management, both decided once from the real scope.
func (a *API) authorizeRequestReads(c *gin.Context) (bool, error) {
	route := c.Request.Method + " " + c.FullPath()
	actor := serverActor(c)
	ctx := c.Request.Context()
	kind := ""
	permission := ""
	preview := false
	switch route {
	case "GET /api/me/membership-requests":
		return true, nil
	case "GET /api/teams/:id/join-info":
		kind, preview = "team", true
	case "GET /api/teams/:id/join-settings":
		kind, permission = "team", iam.ReadProject
	case "GET /api/teams/:id/membership-requests":
		kind, permission = "team", iam.ManageMembers
	default:
		return false, nil
	}
	scope := iam.Scope{Kind: kind, ID: requestID(c.Param("id"))}
	if preview {
		host, err := a.Requests.Host(ctx, scope)
		if err != nil {
			return true, err
		}
		c.Set("joinHost", host)
		return true, nil
	}
	resource := iam.Resource{Kind: iam.ResourceTeam, ID: scope.ID}
	decision, err := a.Access.Resolve(ctx, resource)
	if err != nil {
		return true, err
	}
	if err := a.Access.Authorize(ctx, actor, decision, permission); err != nil {
		return true, err
	}
	c.Set("requestScope", scope)
	return true, nil
}
