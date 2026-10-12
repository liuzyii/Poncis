package api

import (
	"github.com/gin-gonic/gin"

	"poncis/backend/internal/biz/iam"
)

type joinSettingsRequest struct {
	Policy          string `json:"policy"`
	ExpectedVersion *int64 `json:"expected_version"`
}
type invitationRequest struct {
	Account string `json:"account"`
	RoleID  int64  `json:"role_id,string"`
}
type requestDecisionRequest struct {
	Decision        string `json:"decision"`
	RoleID          *int64 `json:"role_id,string"`
	ExpectedVersion *int64 `json:"expected_version"`
}

// registerRequestWrites owns the join policy, the invitations, the applications and the decisions.
func (a *API) registerRequestWrites(g *gin.RouterGroup) {
	g.PUT("/teams/:id/join-settings", a.respond(200, a.updateJoinSettings))
	g.POST("/teams/:id/invitations", a.respond(201, a.createInvitation))
	g.POST("/teams/:id/applications", a.respond(201, a.createApplication))
	g.POST("/membership-requests/:id/decision", a.respond(200, a.decideMembershipRequest))
}

// updateJoinSettings writes the policy of the scope the entry authorized; zero is only valid for
// the first write, so an omitted version must not read as zero.
func (a *API) updateJoinSettings(c *gin.Context) (any, error) {
	in, err := decode[joinSettingsRequest](c)
	if err != nil {
		return nil, err
	}
	expected, err := requiredVersion(in.ExpectedVersion, true)
	if err != nil {
		return nil, err
	}
	settings, err := a.RequestCommands.Settings(c.Request.Context(), c.MustGet("requestScope").(iam.Scope), iam.SettingsCommand{
		Policy:          in.Policy,
		ExpectedVersion: expected,
	})
	if err != nil {
		return nil, err
	}
	return joinSettingsView(settings), nil
}

// createInvitation stores one invitation with the capabilities the entry decided.
func (a *API) createInvitation(c *gin.Context) (any, error) {
	in, err := decode[invitationRequest](c)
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
	request, err := a.RequestCommands.Invite(c.Request.Context(), serverActor(c), c.MustGet("requestScope").(iam.Scope), c.MustGet("requestCapabilities").(iam.Capabilities), iam.InvitationCommand{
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
	request, err := a.RequestCommands.Apply(c.Request.Context(), serverActor(c), c.MustGet("requestScope").(iam.Scope))
	if err != nil {
		return nil, err
	}
	return requestView(request), nil
}

// decideMembershipRequest consumes the command the entry already prepared from the real request.
func (a *API) decideMembershipRequest(c *gin.Context) (any, error) {
	command := c.MustGet("requestDecision").(iam.RequestDecision)
	request, err := a.RequestCommands.Decide(c.Request.Context(), serverActor(c), c.MustGet("requestScope").(iam.Scope), c.MustGet("requestCapabilities").(iam.Capabilities), command)
	if err != nil {
		return nil, err
	}
	return requestView(request), nil
}

// authorizeRequestWrites declares the entry policy of the request writes. Settings need project
// management and invitations need member management, both decided once from the host's real scope.
// An application needs only a signed-in identity and a real host, because the host's own policy
// decides. A decision reads the real request first: its scope and whether this action needs member
// management follow from the record itself. Recipient actions and an applicant's withdrawal need
// no role read; withdrawing any outgoing invitation needs member management once at entry.
func (a *API) authorizeRequestWrites(c *gin.Context) (bool, error) {
	route := c.Request.Method + " " + c.FullPath()
	actor := serverActor(c)
	ctx := c.Request.Context()
	kind := ""
	action := ""
	switch route {
	case "PUT /api/teams/:id/join-settings":
		kind, action = "team", "settings"
	case "POST /api/teams/:id/invitations":
		kind, action = "team", "invite"
	case "POST /api/teams/:id/applications":
		kind, action = "team", "apply"
	case "POST /api/membership-requests/:id/decision":
		action = "decide"
	default:
		return false, nil
	}
	if action == "decide" {
		in, err := decode[requestDecisionRequest](c)
		if err != nil {
			return true, err
		}
		if in.RoleID != nil {
			if err = requireID(*in.RoleID); err != nil {
				return true, err
			}
		}
		expected, err := requiredVersion(in.ExpectedVersion, false)
		if err != nil {
			return true, err
		}
		current, err := a.Requests.Request(ctx, requestID(c.Param("id")))
		if err != nil {
			return true, err
		}
		needsManagement, err := iam.DecisionNeedsManagement(actor, current, in.Decision)
		if err != nil {
			return true, err
		}
		capabilities := iam.Capabilities{}
		if needsManagement {
			capabilities, err = a.Access.Capability(ctx, actor, current.Scope, iam.ManageMembers)
			if err != nil {
				return true, err
			}
		}
		c.Set("requestScope", current.Scope)
		c.Set("requestCapabilities", capabilities)
		c.Set("requestDecision", iam.RequestDecision{
			ID:              requestID(c.Param("id")),
			Decision:        in.Decision,
			RoleID:          in.RoleID,
			ExpectedVersion: expected,
		})
		return true, nil
	}
	scope := iam.Scope{Kind: kind, ID: requestID(c.Param("id"))}
	resource := iam.Resource{Kind: iam.ResourceTeam, ID: scope.ID}
	resolved, err := a.Access.Resolve(ctx, resource)
	if err != nil {
		return true, err
	}
	switch action {
	case "settings":
		if err = a.Access.Authorize(ctx, actor, resolved, iam.ManageProject); err != nil {
			return true, err
		}
	case "invite":
		capabilities, err := a.Access.Capability(ctx, actor, resolved, iam.ManageMembers)
		if err != nil {
			return true, err
		}
		c.Set("requestCapabilities", capabilities)
	}
	c.Set("requestScope", scope)
	return true, nil
}
