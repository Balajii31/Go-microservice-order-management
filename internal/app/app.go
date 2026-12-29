// Package app is the shared service bootstrap: config, DB pool,
// migrations, HTTP server with graceful shutdown, and /healthz.
package app

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Balajii31/event-driven-ecommerce-oms/internal/config"
	"github.com/Balajii31/event-driven-ecommerce-oms/internal/db"
	"github.com/Balajii31/event-driven-ecommerce-oms/internal/httpx"
	"github.com/Balajii31/event-driven-ecommerce-oms/internal/logging"
	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Deps are handed to each service's route registration function.
type Deps struct {
	Config  config.Config
	Logger  *slog.Logger
	Pool    *pgxpool.Pool
	Queries *db.Queries
}

// Run starts a service. register adds the service's routes to the router.
func Run(serviceName, defaultPort string, register func(r chi.Router, deps Deps)) {
	cfg := config.Load(serviceName, defaultPort)
	logger := logging.New(serviceName)

	ctx := context.Background()
	pool, err := db.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		logger.Error("database connect failed", "error", err)
		os.Exit(1)
	}
	defer pool.Close()

	if err := db.Migrate(ctx, pool, cfg.MigrationsDir); err != nil {
		logger.Error("migrations failed", "error", err)
		os.Exit(1)
	}

	deps := Deps{Config: cfg, Logger: logger, Pool: pool, Queries: db.New(pool)}

	r := chi.NewRouter()
	r.Use(logging.Middleware(logger))
	r.Get("/healthz", func(w http.ResponseWriter, req *http.Request) {
		if err := pool.Ping(req.Context()); err != nil {
			httpx.Error(w, http.StatusServiceUnavailable, "database unavailable")
			return
		}
		httpx.JSON(w, http.StatusOK, map[string]string{
			"status": "ok", "service": serviceName,
		})
	})
	register(r, deps)

	srv := &http.Server{
		Addr:         ":" + cfg.Port,
		Handler:      r,
		ReadTimeout:  10 * time.Second,
		WriteTimeout: 15 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	go func() {
		logger.Info("listening", "port", cfg.Port)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("server failed", "error", err)
			os.Exit(1)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop
	logger.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdownCtx)
}
