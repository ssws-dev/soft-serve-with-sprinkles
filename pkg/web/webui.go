package web

import (
	"context"
	"net/http"

	"github.com/charmbracelet/soft-serve/pkg/config"
	"github.com/charmbracelet/soft-serve/pkg/webui"
	"github.com/gorilla/mux"
)

// WebUIController serves the embedded "sprinkles" web interface.
//
// It must be registered before GitController: it installs a catch-all route
// guarded by webui.IsUIRequest, which claims the home page, embedded assets,
// and browser navigations while letting all git protocol traffic fall through
// to the git handlers.
func WebUIController(ctx context.Context, r *mux.Router) {
	h := webui.Handler(skinFromConfig(config.FromContext(ctx)))
	r.NewRoute().MatcherFunc(func(req *http.Request, _ *mux.RouteMatch) bool {
		return webui.IsUIRequest(req)
	}).Handler(h)
}
