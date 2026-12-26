package web

import (
	"context"
	"net/http"

	"charm.land/log/v2"
	"github.com/gorilla/handlers"
	"github.com/gorilla/mux"
	"ssws.dev/soft/pkg/config"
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

	// Jujutsu's own protocol, passed on to the companion service when one
	// is configured. Before the web UI and Git, which would otherwise read
	// these paths as a page or a repository.
	JJController(ctx, router)

	// Web UI routes (embedded SPA). Registered before Git so it can claim
	// browser and asset requests; all git protocol traffic falls through.
	// See pkg/webui.IsUIRequest.
	WebUIController(ctx, router)

	// Git routes
	GitController(ctx, router)

	router.PathPrefix("/").HandlerFunc(renderNotFound)

	cfg := config.FromContext(ctx)

	// Tenant resolution runs before routing so every handler above can ask
	// which white-labeled host (if any) the request arrived on.
	h := NewTenantHandler(cfg)(router)
	h = NewLoggingMiddleware(h, logger)
	// Context handler
	// Adds context to the request
	h = NewContextHandler(ctx)(h)
	h = handlers.RecoveryHandler()(h)

	h = handlers.CORS(handlers.AllowedHeaders(cfg.HTTP.CORS.AllowedHeaders),
		handlers.AllowedOrigins(cfg.HTTP.CORS.AllowedOrigins),
		handlers.AllowedMethods(cfg.HTTP.CORS.AllowedMethods),
	)(h)

	return h
}
