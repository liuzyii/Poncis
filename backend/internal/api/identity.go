package api

import (
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"poncis/backend/internal/biz"
	biziam "poncis/backend/internal/biz/iam"
)

type accountResponse struct {
	ID            int64  `json:"id,string"`
	Name          string `json:"name"`
	Email         string `json:"email"`
	Disabled      bool   `json:"disabled"`
	Admin         bool   `json:"admin"`
	IsPlaceholder bool   `json:"is_placeholder"`
}
type profileRequest struct {
	Name            *string `json:"name"`
	Email           *string `json:"email"`
	CurrentPassword string  `json:"current_password"`
}
type passwordRequest struct {
	CurrentPassword string `json:"current_password"`
	Password        string `json:"password"`
}

func (a *API) registerIdentity(g *gin.RouterGroup) {
	g.GET("/me", a.respond(200, a.currentAccount))
	g.PATCH("/me", a.respond(200, a.editOwnProfile))
	g.POST("/me/password", a.respond(204, a.changeOwnPassword))
	g.POST("/auth/logout", a.respond(204, a.logout))
	g.POST("/users", a.respond(201, a.createAccount))
	g.GET("/users", a.respond(200, a.listAccounts))
	g.PATCH("/users/:id", a.respond(200, a.updateAccount))
}

func (a *API) authorizeIdentity(c *gin.Context) (bool, error) {
	switch c.Request.Method + " " + c.FullPath() {
	case "GET /api/me", "PATCH /api/me", "POST /api/me/password", "POST /api/auth/logout":
		return true, nil
	case "GET /api/users", "POST /api/users", "PATCH /api/users/:id":
		if !actor(c).Admin {
			return true, forbidden()
		}
		return true, nil
	default:
		return false, nil
	}
}

func accountView(account biziam.Account) accountResponse {
	return accountResponse{
		ID:            account.ID,
		Name:          account.Name,
		Email:         account.Email,
		Disabled:      account.Disabled,
		Admin:         account.Admin,
		IsPlaceholder: account.IsPlaceholder,
	}
}

// createAccount is the administrative account endpoint; the actor comes from the server session.
func (a *API) createAccount(c *gin.Context) (any, error) {
	in, err := decode[struct {
		Name     string `json:"name"`
		Email    string `json:"email"`
		Password string `json:"password"`
		Admin    bool   `json:"admin"`
	}](c)
	if err != nil {
		return nil, err
	}
	account, err := a.Identity.CreateAccount(c.Request.Context(), serverActor(c), biziam.CreateAccountCommand{
		Name:     in.Name,
		Email:    in.Email,
		Password: in.Password,
		Admin:    in.Admin,
	})
	if err != nil {
		return nil, err
	}
	return accountView(account), nil
}

func (a *API) listAccounts(c *gin.Context) (any, error) {
	return pageResponse(c, func(page biz.Page) (biz.PageResult[biziam.Account], error) {
		return a.Identity.Accounts(c.Request.Context(), serverActor(c), page)
	}, accountView)
}

func (a *API) updateAccount(c *gin.Context) (any, error) {
	in, err := decode[struct {
		Disabled *bool   `json:"disabled"`
		Password *string `json:"password"`
		Admin    *bool   `json:"admin"`
	}](c)
	if err != nil {
		return nil, err
	}
	account, err := a.Identity.UpdateAccount(c.Request.Context(), serverActor(c), biziam.UpdateAccountCommand{
		ID:       requestID(c.Param("id")),
		Disabled: in.Disabled,
		Password: in.Password,
		Admin:    in.Admin,
	})
	if err != nil {
		return nil, err
	}
	return accountView(account), nil
}

func (a *API) editOwnProfile(c *gin.Context) (any, error) {
	in, err := decode[profileRequest](c)
	if err != nil {
		return nil, err
	}
	account, err := a.Identity.EditProfile(c.Request.Context(), serverActor(c), biziam.ProfileCommand{
		Name:            in.Name,
		Email:           in.Email,
		CurrentPassword: in.CurrentPassword,
	})
	if err != nil {
		return nil, err
	}
	return accountView(account), nil
}

func (a *API) changeOwnPassword(c *gin.Context) (any, error) {
	in, err := decode[passwordRequest](c)
	if err != nil {
		return nil, err
	}
	return nil, a.Identity.ChangePassword(c.Request.Context(), serverActor(c), biziam.PasswordCommand{
		CurrentPassword: in.CurrentPassword,
		Password:        in.Password,
	})
}

func (a *API) authenticate() gin.HandlerFunc {
	return func(c *gin.Context) {
		token := ""
		header := c.GetHeader("Authorization")
		if header != "" {
			if !strings.HasPrefix(header, "Bearer ") {
				a.fail(c, unauthorized())
				return
			}
			token = strings.TrimPrefix(header, "Bearer ")
		} else {
			token, _ = c.Cookie("poncis_session")
			if c.Request.Method != "GET" && c.Request.Method != "HEAD" && c.GetHeader("Origin") != a.Config.PublicURL {
				a.fail(c, forbidden())
				return
			}
		}
		account, err := a.Identity.Authenticate(c.Request.Context(), token)
		if err != nil {
			a.fail(c, err)
			return
		}
		// One decision per short request. A long-lived socket must observe a later revocation,
		// so the event stream keeps checking on every message and keepalive.
		c.Set("actor", account)
		c.Set("token", token)
		c.Next()
	}
}
func actor(c *gin.Context) biziam.Account { return c.MustGet("actor").(biziam.Account) }

// serverActor is the server-authenticated identity in business terms.
func serverActor(c *gin.Context) biz.Actor {
	u := actor(c)
	return biz.Actor{ID: u.ID, Name: u.Name, Admin: u.Admin}
}

func (a *API) login(c *gin.Context) (any, error) {
	if !a.loginLimiter.Allow() {
		c.Header("Retry-After", "1")
		return nil, &HTTPError{Status: 429, Code: "rate_limited", Message: "Too many login attempts"}
	}
	select {
	case a.loginSlots <- struct{}{}:
		defer func() { <-a.loginSlots }()
	default:
		c.Header("Retry-After", "1")
		return nil, &HTTPError{Status: 429, Code: "rate_limited", Message: "Too many login attempts"}
	}

	in, err := decode[struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}](c)
	if err != nil {
		return nil, err
	}
	result, err := a.Identity.Login(c.Request.Context(), in.Email, in.Password)
	if err != nil {
		return nil, err
	}
	a.sessionCookie(c, result.Token, result.ExpiresAt, 0)
	return gin.H{"user": accountView(result.Account), "token": result.Token, "expires_at": result.ExpiresAt}, nil
}

func (a *API) logout(c *gin.Context) (any, error) {
	err := a.Identity.Logout(c.Request.Context(), c.GetString("token"))
	a.sessionCookie(c, "", time.Time{}, -1)
	return nil, err
}

func (a *API) currentAccount(c *gin.Context) (any, error) {
	return accountView(actor(c)), nil
}

func (a *API) sessionCookie(c *gin.Context, token string, expires time.Time, maxAge int) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name: "poncis_session", Value: token, Path: "/", Expires: expires, MaxAge: maxAge,
		HttpOnly: true, Secure: strings.HasPrefix(a.Config.PublicURL, "https://"), SameSite: http.SameSiteStrictMode,
	})
}
