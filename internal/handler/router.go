// Package handler turns HTTP requests into service calls and results into responses.
package handler

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"github.com/bhagyanshgarg/helpdesk-ai/internal/middleware"
	"github.com/bhagyanshgarg/helpdesk-ai/internal/model"
	"github.com/bhagyanshgarg/helpdesk-ai/internal/service"
	"github.com/bhagyanshgarg/helpdesk-ai/pkg/ratelimit"
	"github.com/bhagyanshgarg/helpdesk-ai/pkg/response"
)

// Deps are the handlers the router mounts; each milestone adds some.
type Deps struct {
	Auth    *AuthHandler
	Admin   *AdminHandler
	Tickets *TicketHandler
	KB      *KBHandler
	Drafts  *DraftHandler
}

// Options are the router settings that come from config (or tests).
type Options struct {
	CORSAllowedOrigins []string
	TrustedProxies     []string
	RateLimit          int           // requests per Window per client IP, all routes; 0 = off
	LoginRateLimit     int           // login attempts per Window per client IP; 0 = off
	Window             time.Duration // length of the rate-limit window
	Logger             *zap.Logger   // nil = no logging
	Ready              func(context.Context) error
}

// NewRouter builds the engine: request ID, security headers, request log,
// panic recovery, the single error handler, health probes, CORS, the global
// rate limit, the public auth routes and the token-protected routes.
func NewRouter(d Deps, opts Options) *gin.Engine {
	response.UseJSONFieldNames()
	r := gin.New()
	// Never believe X-Forwarded-For unless the peer is a listed proxy; otherwise
	// anyone could pick their own IP and dodge the rate limit.
	if err := r.SetTrustedProxies(opts.TrustedProxies); err != nil {
		panic(err) // config.Load has already validated the list
	}
	log := opts.Logger
	if log == nil {
		log = zap.NewNop()
	}
	r.Use(middleware.RequestID(), middleware.SecurityHeaders(), middleware.RequestLogger(log), middleware.Recovery(log), middleware.ErrorHandler(log))
	// Probes are registered before CORS and the rate limit, so a busy platform
	// checking every second can never be answered with 429.
	registerHealth(r, log, opts.Ready)
	if len(opts.CORSAllowedOrigins) > 0 {
		r.Use(middleware.CORS(opts.CORSAllowedOrigins))
	}
	if opts.RateLimit > 0 {
		r.Use(middleware.RateLimit(ratelimit.New(opts.RateLimit, opts.Window)))
	}
	r.NoRoute(func(c *gin.Context) { _ = c.Error(response.NotFound("route not found")) })

	v1 := r.Group("/api/v1")
	loginLimit := gin.HandlerFunc(func(c *gin.Context) { c.Next() })
	if opts.LoginRateLimit > 0 {
		loginLimit = middleware.RateLimit(ratelimit.New(opts.LoginRateLimit, opts.Window))
	}
	d.Auth.registerPublic(v1, loginLimit)

	protected := v1.Group("", middleware.AuthRequired(d.Auth.svc)) // everything below needs a valid access token
	protected.GET("/auth/me", d.Auth.me)
	d.Tickets.register(protected)
	d.KB.register(protected)
	d.Drafts.register(protected)
	d.Admin.register(protected.Group("/admin", middleware.RequireRole(model.RoleAdmin)))
	return r
}

// parseID reads a positive :id from the path, or records a 400 and returns false.
func parseID(c *gin.Context) (uint, bool) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		_ = c.Error(&middleware.BadIDError{})
		return 0, false
	}
	return uint(id), true
}

func currentUser(c *gin.Context) service.CurrentUser { return middleware.CurrentUser(c) }

// registerHealth adds the probe routes. /healthz says the process is alive and
// never touches the database; /readyz says it can serve traffic, so it pings
// the database and answers 503 when that fails.
func registerHealth(r *gin.Engine, log *zap.Logger, ready func(context.Context) error) {
	r.GET("/healthz", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"status": "ok"}) })
	r.GET("/readyz", func(c *gin.Context) {
		if ready != nil {
			ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
			defer cancel()
			if err := ready(ctx); err != nil {
				middleware.Log(c, log).Error("not ready", zap.Error(err))
				c.JSON(http.StatusServiceUnavailable, gin.H{"status": "unavailable"})
				return
			}
		}
		c.JSON(http.StatusOK, gin.H{"status": "ready"})
	})
}
