package api

import (
	"context"
	"net/url"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/gin-gonic/gin"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/iam"
)

func (a *API) registerEvents() {
	a.Engine.GET("/ws", a.authenticate(), a.streamEvents)
}

func (a *API) streamEvents(c *gin.Context) {
	if origin := c.GetHeader("Origin"); origin != "" && origin != a.Config.PublicURL {
		a.fail(c, forbidden())
		return
	}
	id := requestID(c.Query("project_id"))
	if e := requireID(id); e != nil {
		a.fail(c, e)
		return
	}
	scope, e := a.Access.Resolve(c.Request.Context(), iam.Resource{Kind: iam.ResourceProject, ID: id})
	if e == nil {
		e = a.Access.Authorize(c.Request.Context(), serverActor(c), scope, iam.ReadFile)
	}
	if e != nil {
		a.fail(c, e)
		return
	}
	origin, _ := url.Parse(a.Config.PublicURL)
	conn, e := websocket.Accept(c.Writer, c.Request, &websocket.AcceptOptions{OriginPatterns: []string{origin.Host}, CompressionMode: websocket.CompressionDisabled})
	if e != nil {
		return
	}
	defer func() { _ = conn.CloseNow() }()
	ctx := conn.CloseRead(c.Request.Context())
	events, unsubscribe := a.Events.Subscribe(id)
	defer unsubscribe()
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	stillAuthorized := func() bool {
		account, err := a.Identity.Authenticate(ctx, c.GetString("token"))
		if err != nil {
			_ = conn.Close(websocket.StatusPolicyViolation, "Authentication expired")
			return false
		}
		actor := biz.Actor{ID: account.ID, Name: account.Name, Admin: account.Admin}
		if err := a.Access.Authorize(ctx, actor, scope, iam.ReadFile); err != nil {
			_ = conn.Close(websocket.StatusPolicyViolation, "Permission revoked")
			return false
		}
		return true
	}
	for {
		select {
		case <-ctx.Done():
			return
		case event := <-events:
			if !stillAuthorized() {
				return
			}
			writeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			e = wsjson.Write(writeCtx, conn, event)
			cancel()
			if e != nil {
				return
			}
		case <-ticker.C:
			if !stillAuthorized() {
				return
			}
			pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			e = conn.Ping(pingCtx)
			cancel()
			if e != nil {
				return
			}
		}
	}
}
