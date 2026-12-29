// Package app is the shared service bootstrap: config, DB pool,
// migrations, Redis cache, outbox relay, HTTP server with graceful
// shutdown, /healthz, /readyz and a lightweight /metrics endpoint.
package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"runtime"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/Balajii31/event-driven-ecommerce-oms/internal/cache"
	"github.com/Balajii31/event-driven-ecommerce-oms/internal/config"
	"github.com/Balajii31/event-driven-ecommerce-oms/internal/db"
	"github.com/Balajii31/event-driven-ecommerce-oms/internal/events"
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
	Cache   *cache.Cache // nil-safe: always misses when Redis is down
}

// SetupFunc starts background workers (consumers) for a service.
// It receives a context cancelled on shutdown and should launch
// goroutines rather than block.
type SetupFunc func(ctx context.Context, deps Deps) error

var (
	startedAt    = time.Now()
	requestCount atomic.Int64
)

// Run starts an HTTP service. register adds routes; optional setup
// funcs start background workers (e.g. order-service's event consumer).
// Every service also runs the outbox relay: SKIP LOCKED claiming makes
// concurrent relays safe, and any service can publish any pending event.
func Run(serviceName, defaultPort string,
	register func(r chi.Router, deps Deps), setups ...SetupFunc) {
	deps, ctx, cancel := bootstrap(serviceName, defaultPort)
	defer cancel()
	defer deps.Pool.Close()

	go events.RunRelay(ctx, deps.Pool, deps.Config.RabbitMQURL, deps.Logger)
	for _, setup := range setups {
		if err := setup(ctx, deps); err != nil {
			deps.Logger.Error("worker setup failed", "error", err)
			os.Exit(1)
		}
	}

	r := chi.NewRouter()
	r.Use(logging.Middleware(deps.Logger))
	r.Use(corsMiddleware)
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			requestCount.Add(1)
			next.ServeHTTP(w, req)
		})
	})
	mountOps(r, deps)
	register(r, deps)
	serve(deps, r, cancel)
}

// RunConsumer starts a worker-only service (inventory/payment/
// notification): no business HTTP API, just /healthz, /readyz,
// /metrics for Compose healthchecks and monitoring, plus the outbox
// relay and the consumer started by setup.
func RunConsumer(serviceName, defaultPort string, setup SetupFunc) {
	deps, ctx, cancel := bootstrap(serviceName, defaultPort)
	defer cancel()
	defer deps.Pool.Close()

	go events.RunRelay(ctx, deps.Pool, deps.Config.RabbitMQURL, deps.Logger)
	if err := setup(ctx, deps); err != nil {
		deps.Logger.Error("consumer setup failed", "error", err)
		os.Exit(1)
	}
	r := chi.NewRouter()
	r.Use(logging.Middleware(deps.Logger))
	r.Use(corsMiddleware)
	mountOps(r, deps)
	serve(deps, r, cancel)
}

// StartConsumer connects to RabbitMQ (retrying) and runs one consumer
// in a goroutine. Used inside SetupFuncs.
func StartConsumer(ctx context.Context, deps Deps,
	cfg events.ConsumerConfig, handler events.Handler) {
	go func() {
		for {
			broker, err := events.Connect(ctx, deps.Config.RabbitMQURL, deps.Logger)
			if err != nil {
				return // ctx cancelled
			}
			err = broker.Consume(ctx, cfg, handler)
			_ = broker.Close()
			if ctx.Err() != nil {
				return
			}
			deps.Logger.Warn("consumer stopped, reconnecting",
				"consumer", cfg.Name, "error", err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(2 * time.Second):
			}
		}
	}()
}

func bootstrap(serviceName, defaultPort string) (Deps, context.Context, context.CancelFunc) {
	cfg := config.Load(serviceName, defaultPort)
	logger := logging.New(serviceName)

	ctx, cancel := context.WithCancel(context.Background())
	pool, err := db.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		logger.Error("database connect failed", "error", err)
		cancel()
		os.Exit(1)
	}
	if err := db.Migrate(ctx, pool, cfg.MigrationsDir); err != nil {
		logger.Error("migrations failed", "error", err)
		cancel()
		os.Exit(1)
	}
	deps := Deps{
		Config:  cfg,
		Logger:  logger,
		Pool:    pool,
		Queries: db.New(pool),
		Cache:   cache.New(cfg.RedisURL, cfg.CacheTTL, logger),
	}
	return deps, ctx, cancel
}

// mountOps adds operational endpoints to every service:
//   - /healthz  liveness: process is up (no dependency checks)
//   - /readyz   readiness: Postgres reachable
//   - /metrics  Prometheus text format: uptime, requests, goroutines
//
// Logs are structured JSON on stdout (slog); in production ship them
// with Fluent Bit / Vector / CloudWatch agent to a central store
// (see docs/aws-deployment.md). /metrics is scrape-ready for
// Prometheus; richer RED metrics per route are Phase 3+ polish.
func mountOps(r chi.Router, deps Deps) {
	r.Get("/healthz", func(w http.ResponseWriter, req *http.Request) {
		httpx.JSON(w, http.StatusOK, map[string]string{
			"status": "ok", "service": deps.Config.ServiceName,
		})
	})
	r.Get("/readyz", func(w http.ResponseWriter, req *http.Request) {
		if err := deps.Pool.Ping(req.Context()); err != nil {
			httpx.Error(w, http.StatusServiceUnavailable, "database unavailable")
			return
		}
		httpx.JSON(w, http.StatusOK, map[string]string{
			"status": "ready", "service": deps.Config.ServiceName,
		})
	})
	r.Get("/metrics", func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4")
		fmt.Fprintf(w, "# HELP oms_uptime_seconds Seconds since process start.\n")
		fmt.Fprintf(w, "# TYPE oms_uptime_seconds gauge\n")
		fmt.Fprintf(w, "oms_uptime_seconds{service=%q} %.0f\n",
			deps.Config.ServiceName, time.Since(startedAt).Seconds())
		fmt.Fprintf(w, "# HELP oms_http_requests_total HTTP requests served.\n")
		fmt.Fprintf(w, "# TYPE oms_http_requests_total counter\n")
		fmt.Fprintf(w, "oms_http_requests_total{service=%q} %d\n",
			deps.Config.ServiceName, requestCount.Load())
		fmt.Fprintf(w, "# HELP oms_goroutines Current goroutine count.\n")
		fmt.Fprintf(w, "# TYPE oms_goroutines gauge\n")
		fmt.Fprintf(w, "oms_goroutines{service=%q} %d\n",
			deps.Config.ServiceName, runtime.NumGoroutine())
	})
}

func serve(deps Deps, handler http.Handler, cancel context.CancelFunc) {
	srv := &http.Server{
		Addr:         ":" + deps.Config.Port,
		Handler:      handler,
		ReadTimeout:  10 * time.Second,
		WriteTimeout: 15 * time.Second,
		IdleTimeout:  60 * time.Second,
	}
	go func() {
		deps.Logger.Info("listening", "port", deps.Config.Port)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			deps.Logger.Error("server failed", "error", err)
			os.Exit(1)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop
	deps.Logger.Info("shutting down")
	cancel() // stop relay + consumers
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer shutdownCancel()
	_ = srv.Shutdown(shutdownCtx)
}

// corsMiddleware allows the React frontend (different origin) to call
// the APIs. Dev default is permissive; set CORS_ORIGIN to the real
// frontend origin in production (see docs/aws-deployment.md).
func corsMiddleware(next http.Handler) http.Handler {
	origin := os.Getenv("CORS_ORIGIN")
	if origin == "" {
		origin = "*"
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", origin)
		w.Header().Set("Access-Control-Allow-Methods",
			"GET, POST, PUT, PATCH, DELETE, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers",
			"Authorization, Content-Type, Idempotency-Key")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}
