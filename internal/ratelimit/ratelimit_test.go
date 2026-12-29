package ratelimit

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestTokenBucketBurstAndRefill(t *testing.T) {
	l := New(1, 3) // 1 req/s sustained, burst 3
	now := time.Now()
	l.now = func() time.Time { return now }

	for i := 0; i < 3; i++ {
		if !l.Allow("1.2.3.4") {
			t.Fatalf("burst request %d should be allowed", i+1)
		}
	}
	if l.Allow("1.2.3.4") {
		t.Fatal("4th immediate request should be denied")
	}
	// Different IP has its own bucket.
	if !l.Allow("5.6.7.8") {
		t.Fatal("other IP should be allowed")
	}
	// After 2 seconds, 2 tokens refill.
	now = now.Add(2 * time.Second)
	if !l.Allow("1.2.3.4") || !l.Allow("1.2.3.4") {
		t.Fatal("refilled requests should be allowed")
	}
	if l.Allow("1.2.3.4") {
		t.Fatal("bucket should be empty again")
	}
	// Long idle does not accumulate beyond burst.
	now = now.Add(time.Hour)
	allowed := 0
	for l.Allow("1.2.3.4") {
		allowed++
	}
	if allowed != 3 {
		t.Fatalf("burst cap: allowed %d, want 3", allowed)
	}
}

func TestMiddlewareReturns429(t *testing.T) {
	l := New(0.001, 1)
	handler := l.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	req := httptest.NewRequest(http.MethodGet, "/products", nil)
	req.RemoteAddr = "9.9.9.9:1234"

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("first request: got %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("second request: got %d, want 429", rec.Code)
	}
	if rec.Header().Get("Retry-After") == "" {
		t.Fatal("429 should carry Retry-After")
	}
}
