// Package cache is a small Redis cache-aside helper for product reads.
//
// Pattern: check Redis -> hit returns JSON; miss reads Postgres and
// populates Redis with a TTL. Writes invalidate affected keys.
// Redis is an optimisation, never a dependency: every method degrades
// gracefully (miss / no-op) when Redis is down, so the product
// service keeps working from Postgres alone.
package cache

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

// Cache wraps a Redis client. A nil *Cache is valid and always misses.
type Cache struct {
	rdb    *redis.Client
	ttl    time.Duration
	logger *slog.Logger
}

// New connects to Redis. It never fails hard: if Redis is unreachable
// it logs a warning and returns a cache that still tries per-request
// (go-redis reconnects automatically when Redis comes back).
func New(redisURL string, ttl time.Duration, logger *slog.Logger) *Cache {
	opts, err := redis.ParseURL(redisURL)
	if err != nil {
		logger.Warn("invalid REDIS_URL, caching disabled", "error", err)
		return nil
	}
	c := &Cache{rdb: redis.NewClient(opts), ttl: ttl, logger: logger}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := c.rdb.Ping(ctx).Err(); err != nil {
		logger.Warn("redis unreachable at startup, will retry per request", "error", err)
	} else {
		logger.Info("connected to redis")
	}
	return c
}

// Key builders (pure functions, unit-tested).
func ProductKey(id uuid.UUID) string { return "products:id:" + id.String() }
func ProductListKey(page, limit int) string {
	return fmt.Sprintf("products:list:page=%d:limit=%d", page, limit)
}
func productListPattern() string { return "products:list:*" }

// GetJSON returns the cached JSON for key. ok=false means miss or
// Redis unavailable — caller should read from Postgres.
func (c *Cache) GetJSON(ctx context.Context, key string) (body []byte, ok bool) {
	if c == nil {
		return nil, false
	}
	body, err := c.rdb.Get(ctx, key).Bytes()
	if errors.Is(err, redis.Nil) {
		return nil, false
	}
	if err != nil {
		c.logger.Warn("redis get failed, falling back to db", "key", key, "error", err)
		return nil, false
	}
	return body, true
}

// SetJSON stores v as JSON under key with the configured TTL.
// Failures are logged and ignored.
func (c *Cache) SetJSON(ctx context.Context, key string, v any) {
	if c == nil {
		return
	}
	body, err := json.Marshal(v)
	if err != nil {
		return
	}
	if err := c.rdb.Set(ctx, key, body, c.ttl).Err(); err != nil {
		c.logger.Warn("redis set failed", "key", key, "error", err)
	}
}

// InvalidateProduct drops the detail key for id and every cached
// product-list page. Called after create/update/delete so stale
// catalogue data is never served beyond the write.
func (c *Cache) InvalidateProduct(ctx context.Context, id uuid.UUID) {
	if c == nil {
		return
	}
	keys := []string{ProductKey(id)}
	iter := c.rdb.Scan(ctx, 0, productListPattern(), 100).Iterator()
	for iter.Next(ctx) {
		keys = append(keys, iter.Val())
	}
	if err := c.rdb.Del(ctx, keys...).Err(); err != nil {
		c.logger.Warn("redis invalidate failed", "error", err)
	}
}

// InvalidateProductLists drops cached list pages (after product create).
func (c *Cache) InvalidateProductLists(ctx context.Context) {
	if c == nil {
		return
	}
	var keys []string
	iter := c.rdb.Scan(ctx, 0, productListPattern(), 100).Iterator()
	for iter.Next(ctx) {
		keys = append(keys, iter.Val())
	}
	if len(keys) > 0 {
		if err := c.rdb.Del(ctx, keys...).Err(); err != nil {
			c.logger.Warn("redis invalidate lists failed", "error", err)
		}
	}
}
