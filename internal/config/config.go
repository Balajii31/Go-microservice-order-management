// Package config loads service configuration from environment variables.
package config

import (
	"os"
	"strconv"
	"time"
)

// Config holds runtime settings shared by all services.
type Config struct {
	ServiceName   string
	Port          string
	DatabaseURL   string
	JWTSecret     string
	JWTExpiry     time.Duration
	MigrationsDir string

	// Phase 2: messaging, cache, rate limiting, simulated payments.
	RabbitMQURL        string
	RedisURL           string
	CacheTTL           time.Duration
	RateLimitRPS       float64
	RateLimitBurst     float64
	AuthRateLimitRPS   float64
	AuthRateLimitBurst float64
	PaymentLimitCents  int64
}

// Load reads configuration for the named service. defaultPort is used when
// PORT is not set (each service has its own conventional port).
func Load(serviceName, defaultPort string) Config {
	return Config{
		ServiceName: serviceName,
		Port:        env("PORT", defaultPort),
		DatabaseURL: env("DATABASE_URL",
			"postgres://oms:oms@localhost:5432/oms?sslmode=disable"),
		// DEV-ONLY default so the project runs locally out of the box.
		// Always set a strong JWT_SECRET in any real deployment.
		JWTSecret:     env("JWT_SECRET", "dev-only-secret-change-me"),
		JWTExpiry:     time.Duration(envInt("JWT_EXPIRY_HOURS", 24)) * time.Hour,
		MigrationsDir: env("MIGRATIONS_DIR", "db/migrations"),

		RabbitMQURL: env("RABBITMQ_URL", "amqp://oms:oms@localhost:5672/"),
		RedisURL:    env("REDIS_URL", "redis://localhost:6379/0"),
		CacheTTL:    time.Duration(envInt("CACHE_TTL_SECONDS", 60)) * time.Second,
		// Public catalogue / order endpoints.
		RateLimitRPS:   envFloat("RATE_LIMIT_RPS", 20),
		RateLimitBurst: envFloat("RATE_LIMIT_BURST", 40),
		// Stricter limit on credential endpoints (brute-force defence).
		AuthRateLimitRPS:   envFloat("AUTH_RATE_LIMIT_RPS", 2),
		AuthRateLimitBurst: envFloat("AUTH_RATE_LIMIT_BURST", 5),
		// Simulated gateway declines above this (default ₹1,00,000).
		// Lower it to demo the payment.failed compensation path.
		PaymentLimitCents: int64(envInt("PAYMENT_LIMIT_CENTS", 10_000_000)),
	}
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func envInt(key string, fallback int) int {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return fallback
}

func envFloat(key string, fallback float64) float64 {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.ParseFloat(v, 64); err == nil {
			return n
		}
	}
	return fallback
}
