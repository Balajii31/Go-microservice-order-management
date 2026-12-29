package cache

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestCacheKeys(t *testing.T) {
	id := uuid.MustParse("550e8400-e29b-41d4-a716-446655440000")
	if got := ProductKey(id); got != "products:id:550e8400-e29b-41d4-a716-446655440000" {
		t.Fatalf("ProductKey = %q", got)
	}
	if got := ProductListKey(2, 20); got != "products:list:page=2:limit=20" {
		t.Fatalf("ProductListKey = %q", got)
	}
	// Different pages must not collide.
	if ProductListKey(1, 20) == ProductListKey(2, 20) {
		t.Fatal("list keys collide across pages")
	}
}

func TestNilCacheDegradesGracefully(t *testing.T) {
	var c *Cache // Redis down / disabled
	ctx := context.Background()
	if _, ok := c.GetJSON(ctx, "k"); ok {
		t.Fatal("nil cache must always miss")
	}
	c.SetJSON(ctx, "k", map[string]string{"a": "b"}) // must not panic
	c.InvalidateProduct(ctx, uuid.New())
	c.InvalidateProductLists(ctx)
}

func TestUnreachableRedisDegradesGracefully(t *testing.T) {
	// Nothing listens on 6399: every op must degrade, not error/panic.
	c := New("redis://localhost:6399/0", time.Minute, testLogger())
	if c == nil {
		t.Fatal("cache should be constructed even if Redis is down")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, ok := c.GetJSON(ctx, ProductListKey(1, 20)); ok {
		t.Fatal("unreachable Redis must miss")
	}
	c.SetJSON(ctx, "k", 1)
	c.InvalidateProduct(ctx, uuid.New())
}

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}
