package web

import (
	"context"
	"net/http"

	"charm.land/log/v2"
	"github.com/charmbracelet/soft-serve/pkg/config"
	"github.com/gorilla/handlers"
	"github.com/gorilla/mux"
)

// NewRouter returns a new HTTP router.
func NewRouter(ctx context.Context) http.Handler {
	logger := log.FromContext(ctx).WithPrefix("http")
	router := mux.NewRouter()

	// Health routes
	HealthController(ctx, router)

	// JSON API (/api/v1/...). Registered before the web UI and git so API
	// paths are never shadowed by the SPA matcher or the greedy git routes.
	APIController(ctx, router)

	// Per-instance logo/favicon at fixed paths. Registered before the web
	// UI and Git so they are never read as a repository named "skin".
	SkinController(ctx, router)

	// Web UI routes (embedded SPA). Registered before Git so it can claim
	// browser and asset requests; all git protocol traffic falls through.
	// See pkg/webui.IsUIRequest.
	WebUIController(ctx, router)

	// Git routes
	GitController(ctx, router)

	router.PathPrefix("/").HandlerFunc(renderNotFound)

	// Context handler
	// Adds context to the request
	h := NewLoggingMiddleware(router, logger)
	h = NewContextHandler(ctx)(h)
	h = handlers.RecoveryHandler()(h)

	cfg := config.FromContext(ctx)

	h = handlers.CORS(handlers.AllowedHeaders(cfg.HTTP.CORS.AllowedHeaders),
		handlers.AllowedOrigins(cfg.HTTP.CORS.AllowedOrigins),
		handlers.AllowedMethods(cfg.HTTP.CORS.AllowedMethods),
	)(h)

	return h
}
