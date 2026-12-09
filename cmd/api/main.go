package main

import (
	"context"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"github.com/bhagyanshgarg/helpdesk-ai/internal/ai"
	"github.com/bhagyanshgarg/helpdesk-ai/internal/config"
	"github.com/bhagyanshgarg/helpdesk-ai/internal/database"
	"github.com/bhagyanshgarg/helpdesk-ai/internal/handler"
	"github.com/bhagyanshgarg/helpdesk-ai/internal/logger"
	"github.com/bhagyanshgarg/helpdesk-ai/internal/repository"
	"github.com/bhagyanshgarg/helpdesk-ai/internal/server"
	"github.com/bhagyanshgarg/helpdesk-ai/internal/service"
	"github.com/bhagyanshgarg/helpdesk-ai/internal/triage"
	"github.com/bhagyanshgarg/helpdesk-ai/migrations"
)

const shutdownTimeout = 10 * time.Second

func main() {
	cfg, err := config.Load()
	if err != nil {
		// No logger yet (it needs the config), so use a plain production one.
		boot, _ := zap.NewProduction()
		boot.Fatal("invalid configuration", zap.Error(err)) // exits with code 1
	}
	log, err := logger.New(cfg.AppEnv, cfg.LogLevel)
	if err != nil {
		boot, _ := zap.NewProduction()
		boot.Fatal("logger", zap.Error(err))
	}
	defer func() { _ = log.Sync() }()
	for _, w := range cfg.Warnings {
		log.Warn(w)
	}

	if err := run(cfg, log); err != nil {
		log.Fatal("server stopped", zap.Error(err))
	}
}

func run(cfg config.Config, log *zap.Logger) error {
	db, err := database.Connect(cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer func() { _ = database.Close(db) }()
	if err := database.Migrate(db, migrations.FS); err != nil {
		return err
	}
	log.Info("connected to PostgreSQL, migrations applied")

	gin.SetMode(gin.ReleaseMode) // gin's own console banner is replaced by our structured logs
	users := repository.NewUserRepo(db)
	ticketRepo := repository.NewTicketRepo(db)
	draftRepo := repository.NewDraftRepo(db)
	auth := service.NewAuthService(users, repository.NewRefreshTokenRepo(db), cfg.JWTSecret)
	tickets := service.NewTicketService(ticketRepo, users)

	// Background triage: the pool runs the agent so a request never waits for a model.
	llm := ai.NewClient(cfg.LLMBaseURL, cfg.LLMAPIKey, cfg.LLMModel, cfg.LLMTimeout)
	pool := triage.NewPool(llm, repository.NewSearchRepo(db), repository.NewTriageStore(db), cfg.TriageWorkers,
		triage.WithModel(cfg.LLMModel), triage.WithTimeout(cfg.TriageTimeout), triage.WithLogger(log))
	tickets.SetQueue(pool)
	if err := pool.Resume(context.Background()); err != nil { // tickets that were pending when we last stopped
		log.Error("resume triage", zap.Error(err))
	}

	r := handler.NewRouter(
		handler.Deps{
			Auth:    handler.NewAuthHandler(auth),
			Admin:   handler.NewAdminHandler(service.NewUserService(users), service.NewStatsService(draftRepo)),
			Tickets: handler.NewTicketHandler(tickets),
			KB:      handler.NewKBHandler(service.NewKBService(repository.NewKBRepo(db))),
			Drafts:  handler.NewDraftHandler(service.NewDraftService(draftRepo, ticketRepo), tickets),
		},
		handler.Options{
			CORSAllowedOrigins: cfg.CORSAllowedOrigins,
			TrustedProxies:     cfg.TrustedProxies,
			RateLimit:          100, // requests per minute per client IP, all routes
			LoginRateLimit:     5,   // login attempts per minute per client IP
			Window:             time.Minute,
			Logger:             log,
			Ready:              func(ctx context.Context) error { return database.Ping(ctx, db) },
		})

	srv := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           r,
		ReadHeaderTimeout: 10 * time.Second,
	}

	// Ctrl+C (SIGINT) or SIGTERM (what Docker sends) starts a graceful shutdown.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// Shutdown order: 1. stop taking requests (server.Run), 2. let the running
	// triage finish for a while; queued and interrupted tickets stay pending in
	// the database and are resumed at the next start.
	err = server.Run(ctx, srv, shutdownTimeout, log)
	grace, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	log.Info("stopping triage workers")
	pool.Stop(grace)
	log.Info("triage workers stopped")
	return err
}
