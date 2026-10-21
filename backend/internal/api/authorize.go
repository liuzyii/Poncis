package api

import (
	"github.com/gin-gonic/gin"

	"poncis/backend/internal/biz/iam"
)

// An authorization is bound beside its endpoint. A missing rule always denies entry.
type authorization func(*gin.Context) error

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
func (a *API) requirePermission(kind iam.ResourceKind, permission string) authorization {
	return func(c *gin.Context) error {
		scope, err := a.Access.Resolve(c.Request.Context(), iam.Resource{Kind: kind, ID: requestID(c.Param("id"))})
		if err != nil {
			return err
		}
		return a.Access.Authorize(c.Request.Context(), serverActor(c), scope, permission)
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
