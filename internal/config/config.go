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
