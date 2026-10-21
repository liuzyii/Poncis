package api

import (
	"context"
	"net/url"
	"strconv"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/gin-gonic/gin"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/automation"
	"poncis/backend/internal/biz/iam"
	"poncis/backend/internal/biz/tasks"
)

func (a *API) registerEvents() {
	a.Engine.GET("/ws", a.authenticate(), a.streamEvents)
}

func (a *API) streamEvents(c *gin.Context) {
	a.streamMu.Lock()
	if a.closing {
		a.streamMu.Unlock()
		c.Status(503)
		return
	}
	a.streamWG.Add(1)
	a.streamMu.Unlock()
	defer a.streamWG.Done()
	requestCtx, cancelRequest := context.WithCancel(c.Request.Context())
	streamContext := a.streamContext
	if streamContext == nil {
		streamContext = context.Background()
	}
	stop := context.AfterFunc(streamContext, cancelRequest)
	defer stop()
	defer cancelRequest()
	c.Request = c.Request.WithContext(requestCtx)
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
		e = a.Access.Authorize(c.Request.Context(), serverActor(c), scope, iam.ReadPage)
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
	var prefill <-chan automation.PrefillTask
	if a.PrefillResults != nil {
		var stop func()
		prefill, stop = a.PrefillResults.Subscribe(id, actor(c).ID)
		defer stop()
	}
	var analysis <-chan automation.AnalysisTask
	if a.AnalysisResults != nil {
		var stop func()
		analysis, stop = a.AnalysisResults.Subscribe(id, actor(c).ID)
		defer stop()
	}
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	stillAuthorized := func() bool {
		account, err := a.Identity.Authenticate(ctx, c.GetString("token"))
		if err != nil {
			_ = conn.Close(websocket.StatusPolicyViolation, "Authentication expired")
			return false
		}
		actor := biz.Actor{ID: account.ID, Name: account.Name, Admin: account.Admin}
		if err := a.Access.Authorize(ctx, actor, scope, iam.ReadPage); err != nil {
			_ = conn.Close(websocket.StatusPolicyViolation, "Permission revoked")
			return false
		}
		return true
	}
	for {
		select {
		case <-ctx.Done():
			return
		case event, ok := <-events:
			if !ok {
				return
			}
			if !stillAuthorized() {
				return
			}
			writeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			e = wsjson.Write(writeCtx, conn, event)
			cancel()
			if e != nil {
				return
			}
		case result, ok := <-prefill:
			if !ok {
				return
			}
			if !stillAuthorized() {
				return
			}
			// A deletion can retire the receipt after execution but before this write.
			current, err := a.Automation.Get(ctx, result.ID)
			if err != nil || current.Status != tasks.StatusSucceeded || current.InitiatedBy != actor(c).ID || !current.Metadata().SameIdentity(result.Metadata()) {
				continue
			}
			writeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			e = wsjson.Write(writeCtx, conn, gin.H{"kind": "prefill_result", "project_id": strconv.FormatInt(id, 10), "object_id": strconv.FormatInt(result.ID, 10), "task": prefillDTO(result)})
			cancel()
			if e != nil {
				return
			}
		case result, ok := <-analysis:
			if !ok {
				return
			}
			if !stillAuthorized() {
				return
			}
			// The same deletion, ownership and terminal-success checks gate the pushed page result.
			current, err := a.Automation.GetAnalysis(ctx, result.ID)
			if err != nil || current.Status != tasks.StatusSucceeded || current.InitiatedBy != actor(c).ID || !current.Metadata().SameIdentity(result.Metadata()) {
				continue
			}
			writeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			e = wsjson.Write(writeCtx, conn, gin.H{"kind": "analysis_result", "project_id": strconv.FormatInt(id, 10), "object_id": strconv.FormatInt(result.ID, 10), "task": analysisDTO(result)})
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
