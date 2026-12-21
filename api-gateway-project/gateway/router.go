package main

import (
	"log/slog"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"strings"

	"github.com/RameshwariS/gateway/middleware"
)

// userIDHeader carries the verified caller identity to backend services.
const userIDHeader = "X-User-ID"

// Route maps a path prefix to a backend proxy.
type Route struct {
	Prefix string
	Proxy  http.Handler
}

func mustEnv(key string) string {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		slog.Error("required environment variable is missing", "name", key)
		os.Exit(1)
	}
	return value
}

func mustURL(raw string) *url.URL {
	target, err := url.Parse(raw)
	if err != nil || target.Scheme == "" || target.Host == "" || (target.Scheme != "http" && target.Scheme != "https") {
		slog.Error("invalid service URL", "url", raw)
		os.Exit(1)
	}
	return target
}
// standard library's reverse proxy. It takes an incoming request, rewrites it to point at target (for example http://user-service:8080), forwards it, and streams the response back.
func newProxy(target *url.URL) http.Handler {
	proxy := httputil.NewSingleHostReverseProxy(target)

	// Backends trust X-User-ID as the caller's identity, so the gateway must
	// own that header: drop whatever the client sent and replace it with the
	// user ID that Auth verified from the JWT.
	director := proxy.Director
	proxy.Director = func(req *http.Request) {
		director(req)
		req.Header.Del(userIDHeader)
		if uid, ok := middleware.UserIDFrom(req.Context()); ok {
			req.Header.Set(userIDHeader, uid)
		}
	}

	proxy.ErrorHandler = func(w http.ResponseWriter, r *http.Request, err error) {
		slog.Error("upstream proxy error", "target", target.Host, "path", r.URL.Path, "err", err)
		w.Header().Set("Content-Type", "application/json")
		http.Error(w, `{"error":"service unavailable"}`, http.StatusBadGateway)
	}
	return proxy
}

func newRouter(routes []Route) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for _, route := range routes {
			if r.URL.Path == route.Prefix || strings.HasPrefix(r.URL.Path, route.Prefix+"/") {
				route.Proxy.ServeHTTP(w, r)
				return
			}
		}
		http.NotFound(w, r)
	})
}
