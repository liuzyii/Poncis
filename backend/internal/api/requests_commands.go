package api

import (
	"github.com/gin-gonic/gin"

	"poncis/backend/internal/biz/iam"
)

type invitationRequest struct {
	Account string `json:"account"`
	RoleID  int64  `json:"role_id,string"`
}
type requestDecisionRequest struct {
	Decision        string `json:"decision"`
	ExpectedVersion *int64 `json:"expected_version"`
}

// registerRequestWrites owns invitations, applications and decisions.
func (a *API) registerRequestWrites(g *gin.RouterGroup) {
	g.POST("/teams/:id/invitations", a.respond(201, a.authorizeRequestScope(iam.ManageMembers, true), a.createInvitation))
	g.POST("/teams/:id/applications", a.respond(201, a.authorizeRequestScope("", false), a.createApplication))
	g.POST("/membership-requests/:id/decision", a.respond(200, a.authorizeRequestDecision, a.decideMembershipRequest))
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
	result, err := a.RequestCommands.Apply(c.Request.Context(), serverActor(c), c.MustGet("requestScope").(iam.Scope))
	if err != nil {
		return nil, err
	}
	return joinResultView(result), nil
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

func (a *API) authorizeRequestDecision(c *gin.Context) error {
	in, err := decode[requestDecisionRequest](c)
	if err != nil {
		return err
	}
	expected, err := requiredVersion(in.ExpectedVersion, false)
	if err != nil {
		return err
	}
	current, err := a.Requests.Request(c.Request.Context(), requestID(c.Param("id")))
	if err != nil {
		return err
	}
	capabilities := iam.Capabilities{}
	needsManagement, err := iam.DecisionNeedsManagement(serverActor(c), current, in.Decision)
	if err != nil {
		return err
	}
	if needsManagement {
		capabilities, err = a.Access.Capability(c.Request.Context(), serverActor(c), current.Scope, iam.ManageMembers)
		if err != nil {
			return err
		}
	}
	c.Set("requestScope", current.Scope)
	c.Set("requestCapabilities", capabilities)
	c.Set("requestDecision", iam.RequestDecision{ID: requestID(c.Param("id")), Decision: in.Decision, ExpectedVersion: expected})
	return nil
}
