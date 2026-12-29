// Package ratelimit provides per-IP token-bucket rate limiting
// middleware. In-memory is fine for a single instance per service;
// a multi-instance deployment would move buckets to Redis (documented
// in the README) so limits are shared.
package ratelimit

import (
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/Balajii31/event-driven-ecommerce-oms/internal/httpx"
)

type bucket struct {
	tokens float64
	last   time.Time
}

// Limiter is a per-key token bucket: rps tokens refill per second,
// up to burst. Safe for concurrent use.
type Limiter struct {
	mu      sync.Mutex
	buckets map[string]*bucket
	rps     float64
	burst   float64
	now     func() time.Time // injectable for tests
}

// New creates a limiter allowing rps sustained requests/second per
// key with bursts up to burst.
func New(rps, burst float64) *Limiter {
	return &Limiter{
		buckets: make(map[string]*bucket),
		rps:     rps,
		burst:   burst,
		now:     time.Now,
	}
}

// Allow reports whether one request for key may proceed, consuming a
// token if so.
func (l *Limiter) Allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	b, ok := l.buckets[key]
	if !ok {
		b = &bucket{tokens: l.burst, last: now}
		l.buckets[key] = b
	}
	// Refill proportionally to elapsed time, capped at burst.
	b.tokens += now.Sub(b.last).Seconds() * l.rps
	if b.tokens > l.burst {
		b.tokens = l.burst
	}
	b.last = now
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

// Middleware limits requests per client IP, returning 429 with
// Retry-After when the bucket is empty.
func (l *Limiter) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !l.Allow(clientIP(r)) {
			w.Header().Set("Retry-After", "1")
			httpx.Error(w, http.StatusTooManyRequests, "rate limit exceeded")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func clientIP(r *http.Request) string {
	// Behind a trusted reverse proxy this would read X-Forwarded-For;
	// direct exposure uses the TCP peer. See docs/aws-deployment.md.
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
