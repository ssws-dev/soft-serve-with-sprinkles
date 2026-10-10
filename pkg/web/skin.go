package web

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"charm.land/log/v2"
	"github.com/charmbracelet/soft-serve/pkg/config"
	"github.com/charmbracelet/soft-serve/pkg/webui"
	"github.com/gorilla/mux"
)

// Skin routes. The logo and favicon configured under `skin:` are served at
// fixed paths; the file to serve is decided by the config (already validated
// to sit inside the data directory and to be an image), never by the URL, so
// there is no path to traverse.
const (
	skinLogoPath    = "/skin/logo"
	skinFaviconPath = "/skin/favicon"
)

// SkinController serves the per-instance logo and favicon. It must be
// registered before the web UI and git controllers so these fixed paths are
// never mistaken for a repository named "skin".
func SkinController(ctx context.Context, r *mux.Router) {
	cfg := config.FromContext(ctx)
	r.HandleFunc(skinLogoPath, skinFileHandler(cfg.Skin.Logo)).Methods(http.MethodGet, http.MethodHead)
	// A missing favicon falls back to the logo so one file is enough.
	favicon := cfg.Skin.Favicon
	if favicon == "" {
		favicon = cfg.Skin.Logo
	}
	r.HandleFunc(skinFaviconPath, skinFileHandler(favicon)).Methods(http.MethodGet, http.MethodHead)
}

// skinFromConfig translates the config's skin into what the SPA consumes:
// URLs instead of file paths, and palettes keyed by the CSS custom property
// each color feeds. The variable names are the ones index.css declares under
// @theme; the dark block there is overridden the same way for dark mode.
func skinFromConfig(cfg *config.Config) *webui.Skin {
	s := &webui.Skin{Title: cfg.Skin.Title}
	if cfg.Skin.Logo != "" {
		s.Logo = skinLogoPath
	}
	if cfg.Skin.Favicon != "" || cfg.Skin.Logo != "" {
		s.Favicon = skinFaviconPath
	}
	s.Light = paletteVars(cfg.Skin.Light)
	s.Dark = paletteVars(cfg.Skin.Dark)
	return s
}

// paletteVars maps the semantic palette keys onto index.css's token names.
// Only set colors are emitted, so the stylesheet keeps the default for the
// rest. Returns nil when nothing is set so the JSON omits the mode entirely.
func paletteVars(p config.SkinPalette) map[string]string {
	vars := map[string]string{}
	for name, v := range map[string]string{
		"--color-raspberry": p.Accent,
		"--color-cream":     p.Surface,
		"--color-vanilla":   p.SurfaceAlt,
		"--color-pistachio": p.OK,
		"--color-blueberry": p.Info,
	} {
		if v != "" {
			vars[name] = v
		}
	}
	if len(vars) == 0 {
		return nil
	}
	return vars
}

// skinFileHandler serves one configured image file. An empty path means the
// instance has no such image, which is a 404. The Content-Type comes from the
// extension allowlist the config enforced, never from sniffing the bytes.
func skinFileHandler(path string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if path == "" {
			renderNotFound(w, r)
			return
		}
		f, err := os.Open(path)
		if err != nil {
			log.FromContext(r.Context()).Warn("skin: image not readable", "path", path, "err", err)
			renderNotFound(w, r)
			return
		}
		defer f.Close() //nolint: errcheck
		st, err := f.Stat()
		if err != nil || st.IsDir() {
			renderNotFound(w, r)
			return
		}
		ct, ok := config.SkinImageTypes[strings.ToLower(filepath.Ext(path))]
		if !ok {
			renderNotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", ct)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		// Admins swap a logo rarely; an hour of caching keeps the header
		// snappy without needing a cache-busting URL.
		w.Header().Set("Cache-Control", "public, max-age=3600")
		http.ServeContent(w, r, "", st.ModTime(), f)
	}
}
