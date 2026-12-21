package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/RameshwariS/gateway/middleware"
	"github.com/golang-jwt/jwt/v5"
)

func TestRouterPrefixMatching(t *testing.T) {
	hit := ""
	mark := func(name string) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hit = name })
	}
	router := newRouter([]Route{
		{Prefix: "/users", Proxy: mark("users")},
		{Prefix: "/items", Proxy: mark("items")},
	})

	for path, want := range map[string]string{
		"/users":      "users",
		"/users/1":    "users",
		"/items/2":    "items",
		"/usersadmin": "", // prefix must end at a path boundary
		"/other":      "",
	} {
		hit = ""
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if hit != want {
			t.Errorf("%s routed to %q, want %q", path, hit, want)
		}
		if want == "" && rec.Code != http.StatusNotFound {
			t.Errorf("%s: status %d, want 404", path, rec.Code)
		}
	}
}

// TestProxySetsVerifiedUserID checks that a client cannot impersonate another
// user by sending its own X-User-ID header through the gateway.
func TestProxySetsVerifiedUserID(t *testing.T) {
	var got []string
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Values(userIDHeader)
	}))
	defer backend.Close()

	target, _ := url.Parse(backend.URL)
	secret := "test-secret-that-is-at-least-32-chars!!"
	h := middleware.Auth(secret)(newProxy(target))

	tok, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"user_id": "1", "exp": time.Now().Add(time.Hour).Unix(),
	}).SignedString([]byte(secret))
	if err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodPost, "/items/5/purchase", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set(userIDHeader, "999") // spoof attempt
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status %d, want 200", rec.Code)
	}
	if len(got) != 1 || got[0] != "1" {
		t.Fatalf("backend saw X-User-ID %v, want [1]", got)
	}
}

func TestProxyUpstreamDown(t *testing.T) {
	target, _ := url.Parse("http://127.0.0.1:1") // nothing listens here
	rec := httptest.NewRecorder()
	newProxy(target).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/users", nil))
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status %d, want 502", rec.Code)
	}
}
