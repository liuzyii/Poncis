package api

import (
	"slices"

	"github.com/gin-gonic/gin"

	"poncis/backend/internal/biz/iam"
)

// An authorization is bound beside its endpoint. A missing rule always denies entry.
type authorization func(*gin.Context) error

type scopeAuthorization struct {
	Scope        iam.Scope
	Capabilities iam.Capabilities
}

func authorizedScope(c *gin.Context) scopeAuthorization {
	return c.MustGet("scopeAuthorization").(scopeAuthorization)
}

func signedIn(c *gin.Context) error {
	value, ok := c.Get("actor")
	account, valid := value.(iam.Account)
	if !ok || !valid || account.ID <= 0 {
		return unauthorized()
	}
	return nil
}

func administrator(c *gin.Context) error {
	if err := signedIn(c); err != nil {
		return err
	}
	if !actor(c).Admin {
		return forbidden()
	}
	return nil
}

// requirePermission resolves the actual owner of the resource named by :id.
func (a *API) requirePermission(kind iam.ResourceKind, permission string, additional ...string) authorization {
	return func(c *gin.Context) error {
		scope, err := a.Access.Resolve(c.Request.Context(), iam.Resource{Kind: kind, ID: requestID(c.Param("id"))})
		if err != nil {
			return err
		}
		return a.authorizeScope(c, scope, permission, additional...)
	}
}

func (a *API) authorizeScope(c *gin.Context, scope iam.Scope, permission string, additional ...string) error {
	capabilities, err := a.Access.Capability(c.Request.Context(), serverActor(c), scope, permission)
	if err != nil {
		return err
	}
	for _, required := range additional {
		if !slices.Contains(capabilities.Permissions, required) {
			return forbidden()
		}
	}
	c.Set("scopeAuthorization", scopeAuthorization{Scope: scope, Capabilities: capabilities})
	return nil
}

// Team-filtered lists require membership when a team is selected. An absent
// optional filter lets the business reader return the actor's visible resources.
func (a *API) authorizeTeamFilter(required bool) authorization {
	return func(c *gin.Context) error {
		id := requestID(c.Query("team_id"))
		if id == 0 && !required {
			return nil
		}
		if err := requireID(id); err != nil {
			return err
		}
		scope, err := a.Access.Resolve(c.Request.Context(), iam.Resource{Kind: iam.ResourceTeam, ID: id})
		if err != nil {
			return err
		}
		return a.Access.RequireTeamMember(c.Request.Context(), serverActor(c), scope, "")
	}
}

// resolveScope verifies a target for joining or leaving. The command checks the caller's own
// membership; no management capability is requested or invented here.
func (a *API) resolveScope(kind iam.ResourceKind) authorization {
	return func(c *gin.Context) error {
		scope, err := a.Access.Resolve(c.Request.Context(), iam.Resource{Kind: kind, ID: requestID(c.Param("id"))})
		if err != nil {
			return err
		}
		c.Set("scopeAuthorization", scopeAuthorization{Scope: scope})
		return nil
	}
}

func (a *API) requireMember(kind iam.ResourceKind) authorization {
	return func(c *gin.Context) error {
		scope, err := a.Access.Resolve(c.Request.Context(), iam.Resource{Kind: kind, ID: requestID(c.Param("id"))})
		if err != nil {
			return err
		}
		return a.Access.RequireTeamMember(c.Request.Context(), serverActor(c), scope, "")
	}
}
