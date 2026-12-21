package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

// asUser simulates Auth having already placed a verified user in the context.
func asUser(uid string) *http.Request {
	req := httptest.NewRequest(http.MethodGet, "/users", nil)
	return req.WithContext(context.WithValue(req.Context(), userIDKey, uid))
}

func okHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {})
}

func TestRateLimitBucket(t *testing.T) {
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { rdb.Close() })

	h := RateLimitWithConfig(rdb, RateLimitConfig{Max: 3, Rate: 1, Timeout: time.Second})(okHandler())

	for i := 1; i <= 3; i++ {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, asUser("alice"))
		if rec.Code != http.StatusOK {
			t.Fatalf("request %d: status %d, want 200", i, rec.Code)
		}
	}

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, asUser("alice"))
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("4th request: status %d, want 429", rec.Code)
	}
	if rec.Header().Get("Retry-After") == "" {
		t.Fatal("429 response missing Retry-After header")
	}

	// Buckets are per user: bob is unaffected by alice exhausting hers.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, asUser("bob"))
	if rec.Code != http.StatusOK {
		t.Fatalf("bob: status %d, want 200", rec.Code)
	}
}

func TestRateLimitRedisDown(t *testing.T) {
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr(), MaxRetries: -1})
	t.Cleanup(func() { rdb.Close() })
	mr.Close() // Redis disappears

	for _, tc := range []struct {
		failOpen bool
		want     int
	}{
		{true, http.StatusOK},
		{false, http.StatusServiceUnavailable},
	} {
		h := RateLimitWithConfig(rdb, RateLimitConfig{Max: 3, Rate: 1, Timeout: 200 * time.Millisecond, FailOpen: tc.failOpen})(okHandler())
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, asUser("alice"))
		if rec.Code != tc.want {
			t.Errorf("FailOpen=%v: status %d, want %d", tc.failOpen, rec.Code, tc.want)
		}
	}
}

func TestRateLimitRequiresUser(t *testing.T) {
	h := RateLimitWithConfig(nil, RateLimitConfig{Max: 3, Rate: 1})(okHandler())
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/users", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status %d, want 401", rec.Code)
	}
}
