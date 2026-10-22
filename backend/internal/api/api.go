// Package api adapts HTTP to business use cases. It owns no database or transaction.
package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"runtime/debug"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/time/rate"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/automation"
	bizdelivery "poncis/backend/internal/biz/delivery"
	"poncis/backend/internal/biz/editing"
	biziam "poncis/backend/internal/biz/iam"
	bizproject "poncis/backend/internal/biz/project"
	"poncis/backend/internal/biz/tasks"
	"poncis/backend/internal/biz/terminology"
)

type API struct {
	Dependencies
	Config        Config
	Engine        *gin.Engine
	loginLimiter  *rate.Limiter
	loginSlots    chan struct{}
	streamContext context.Context
	stopStreams   context.CancelFunc
	streamMu      sync.Mutex
	streamWG      sync.WaitGroup
	closing       bool
}

type endpoint func(*gin.Context) (any, error)

// Config contains only HTTP settings, never database or provider configuration.
type Config struct {
	PublicURL   string
	UploadLimit int64
	Version     string
	Revision    string
}

type EventSource interface {
	Subscribe(int64) (<-chan biz.Event, func())
}

// TaskResultSource delivers ephemeral results only to their initiating user.
type TaskResultSource[T any] interface {
	Result(context.Context, tasks.Metadata) (T, bool, error)
	Subscribe(projectID, actorID int64) (<-chan T, func())
}
type PrefillResultSource = TaskResultSource[automation.PrefillTask]
type AnalysisResultSource = TaskResultSource[automation.AnalysisTask]
type Readiness func(context.Context) error

// Dependencies are assembled once. All database, queue and provider handles stay outside HTTP.
type Dependencies struct {
	Automation         *automation.Service
	TermExtraction     *automation.TermExtractionService
	TermTasks          *automation.TermTaskService
	Tasks              *tasks.Service
	TextChecks         *automation.CheckService
	Editing            *editing.Service
	DeliveryAssets     *bizdelivery.AssetService
	DeliveryExports    *bizdelivery.ExportService
	Access             *biziam.AccessService
	Identity           *biziam.IdentityService
	Terms              *terminology.Service
	Teams              *biziam.TeamService
	Management         *biziam.ManagementService
	ManagementCommands *biziam.CommandService
	Projects           *bizproject.Service
	ProjectConfig      *bizproject.ConfigService
	ProjectCreation    *bizproject.CreationService
	Requests           *biziam.RequestService
	RequestCommands    *biziam.RequestCommandService
	Events             EventSource
	PrefillResults     PrefillResultSource
	AnalysisResults    AnalysisResultSource
	Ready              Readiness
	LocalRead          bizdelivery.SignedObjectReader
}

func New(cfg Config, d Dependencies) (*API, error) {
	if d.Automation == nil || d.TermExtraction == nil || d.TermTasks == nil || d.Tasks == nil || d.TextChecks == nil || d.Editing == nil || d.DeliveryAssets == nil || d.DeliveryExports == nil || d.Access == nil || d.Identity == nil || d.Terms == nil || d.Teams == nil || d.Management == nil || d.ManagementCommands == nil || d.Projects == nil || d.ProjectConfig == nil || d.ProjectCreation == nil || d.Requests == nil || d.RequestCommands == nil || d.Events == nil || d.Ready == nil {
		return nil, errors.New("HTTP service dependencies are required")
	}
	gin.SetMode(gin.ReleaseMode)
	a := &API{Dependencies: d, Config: cfg, Engine: gin.New(),
		loginLimiter: rate.NewLimiter(20, 40), loginSlots: make(chan struct{}, 8)}
	a.streamContext, a.stopStreams = context.WithCancel(context.Background())
	_ = a.Engine.SetTrustedProxies(nil)
	a.Engine.Use(recovery(), a.security())
	a.Engine.GET("/healthz", func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		c.JSON(http.StatusOK, gin.H{"version": cfg.Version, "revision": cfg.Revision})
	})
	a.Engine.GET("/livez", func(c *gin.Context) { c.JSON(200, gin.H{"status": "ok"}) })
	a.Engine.GET("/readyz", func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(c.Request.Context(), 3*time.Second)
		defer cancel()
		if err := a.Ready(ctx); err != nil {
			c.JSON(503, gin.H{"status": "unavailable"})
			return
		}
		c.JSON(200, gin.H{"status": "ok"})
	})
	a.Engine.NoRoute(func(c *gin.Context) { a.fail(c, notFound()) })
	a.Engine.POST("/api/auth/login", a.publicResponse(200, a.login))
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		a.Engine.Handle(method, StorageReadPath, a.readLocalObject)
	}
	authed := a.Engine.Group("/api", a.authenticate())
	a.registerIdentity(authed)
	a.registerTeams(authed)
	a.registerManagement(authed)
	a.registerMembershipRequests(authed)
	a.registerProjects(authed)
	a.registerPages(authed)
	a.registerComments(authed)
	a.registerEditing(authed)
	a.registerTerminology(authed)
	a.registerDeliveryDomain(authed)
	a.registerAutomation(authed)
	a.registerTasks(authed)
	a.registerTextChecks(authed)
	a.registerEvents()
	return a, nil
}
func (a *API) Handler() http.Handler { return a.Engine }

// HTTP Shutdown does not drain hijacked WebSocket connections.
func (a *API) CloseStreams() {
	a.streamMu.Lock()
	a.closing = true
	a.stopStreams()
	a.streamMu.Unlock()
	a.streamWG.Wait()
}

// recovery disables Gin's own panic logger, which dumps the panic value and
// request details. Gin still aborts broken connections before calling the
// handler, so those requests never receive a 500 response.
func recovery() gin.HandlerFunc {
	return gin.CustomRecoveryWithWriter(nil, logRecoveredPanic)
}

func logRecoveredPanic(c *gin.Context, recovered any) {
	slog.ErrorContext(c.Request.Context(), "HTTP handler panic",
		"method", c.Request.Method,
		"path", c.FullPath(),
		"panic_type", fmt.Sprintf("%T", recovered),
		"stack", string(debug.Stack()),
	)
	c.AbortWithStatusJSON(500, gin.H{"error": gin.H{"code": "internal_error", "message": "Internal server error"}})
}
