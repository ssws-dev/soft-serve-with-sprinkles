package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/soft-serve/pkg/config"
	"github.com/charmbracelet/soft-serve/pkg/webui"
	"github.com/gorilla/mux"
)

func skinRouter(t *testing.T, cfg *config.Config) http.Handler {
	t.Helper()
	ctx := config.WithContext(context.Background(), cfg)
	r := mux.NewRouter()
	SkinController(ctx, r)
	r.PathPrefix("/").HandlerFunc(renderNotFound)
	return withTestContext(cfg, r)
}

// withTestContext stands in for NewContextHandler + NewTenantHandler: it puts
// the config in the request context and resolves the tenant from Host.
func withTestContext(cfg *config.Config, next http.Handler) http.Handler {
	return NewTenantHandler(cfg)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(config.WithContext(r.Context(), cfg)))
	}))
}

func TestSkinFiles_Served(t *testing.T) {
	td := t.TempDir()
	skinDir := filepath.Join(td, "skin")
	if err := os.MkdirAll(skinDir, 0o755); err != nil {
		t.Fatal(err)
	}
	svg := "<svg xmlns='http://www.w3.org/2000/svg'/>"
	if err := os.WriteFile(filepath.Join(skinDir, "logo.svg"), []byte(svg), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skinDir, "icon.png"), []byte("PNG"), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := &config.Config{DataPath: td, Skin: config.SkinConfig{Logo: "skin/logo.svg", Favicon: "skin/icon.png"}}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	h := skinRouter(t, cfg)

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/skin/logo", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("logo status = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "image/svg+xml" {
		t.Errorf("logo Content-Type = %q, want image/svg+xml", ct)
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("missing nosniff")
	}
	if !strings.Contains(rec.Header().Get("Cache-Control"), "max-age") {
		t.Errorf("missing cache header")
	}
	if rec.Body.String() != svg {
		t.Errorf("logo body = %q", rec.Body.String())
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/skin/favicon", nil))
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/png" {
		t.Errorf("favicon: status %d type %q", rec.Code, rec.Header().Get("Content-Type"))
	}
}

func TestSkinFiles_FaviconFallsBackToLogo(t *testing.T) {
	td := t.TempDir()
	if err := os.WriteFile(filepath.Join(td, "logo.webp"), []byte("RIFF"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{DataPath: td, Skin: config.SkinConfig{Logo: "logo.webp"}}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	skinRouter(t, cfg).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/skin/favicon", nil))
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/webp" {
		t.Errorf("favicon fallback: status %d type %q", rec.Code, rec.Header().Get("Content-Type"))
	}
}

func TestSkinFiles_NotFoundCases(t *testing.T) {
	td := t.TempDir()

	// No skin configured at all.
	cfg := &config.Config{DataPath: td}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"/skin/logo", "/skin/favicon"} {
		rec := httptest.NewRecorder()
		skinRouter(t, cfg).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, p, nil))
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s with no skin: status %d, want 404", p, rec.Code)
		}
	}

	// Configured but the file is missing on disk.
	cfg = &config.Config{DataPath: td, Skin: config.SkinConfig{Logo: "missing.svg"}}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	skinRouter(t, cfg).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/skin/logo", nil))
	if rec.Code != http.StatusNotFound {
		t.Errorf("missing file: status %d, want 404", rec.Code)
	}

	// The URL never selects a file: nothing under /skin/ but the two names.
	for _, p := range []string{"/skin/../config.yaml", "/skin/logo/../../config.yaml", "/skin/other"} {
		rec := httptest.NewRecorder()
		skinRouter(t, cfg).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, p, nil))
		if rec.Code == http.StatusOK && strings.Contains(rec.Body.String(), "name:") {
			t.Errorf("%s leaked a file", p)
		}
	}
}

func TestSkinFromConfig(t *testing.T) {
	cfg := &config.Config{Skin: config.SkinConfig{}}
	if s := skinFromConfig(cfg); !s.IsZero() {
		t.Errorf("empty config produced non-zero skin: %+v", s)
	}

	cfg = &config.Config{Skin: config.SkinConfig{
		Title: "Forge",
		Logo:  "/data/skin/logo.svg",
		Light: config.SkinPalette{Accent: "#111", OK: "#222"},
		Dark:  config.SkinPalette{Surface: "#333", SurfaceAlt: "#444", Info: "#555"},
	}}
	want := &webui.Skin{
		Title:   "Forge",
		Logo:    "/skin/logo",
		Favicon: "/skin/favicon",
		Light:   map[string]string{"--color-raspberry": "#111", "--color-pistachio": "#222"},
		Dark:    map[string]string{"--color-cream": "#333", "--color-vanilla": "#444", "--color-blueberry": "#555"},
	}
	got := skinFromConfig(cfg)
	if got.Title != want.Title || got.Logo != want.Logo || got.Favicon != want.Favicon {
		t.Errorf("got %+v, want %+v", got, want)
	}
	for mode, pair := range map[string][2]map[string]string{"light": {got.Light, want.Light}, "dark": {got.Dark, want.Dark}} {
		if len(pair[0]) != len(pair[1]) {
			t.Errorf("%s: got %v, want %v", mode, pair[0], pair[1])
			continue
		}
		for k, v := range pair[1] {
			if pair[0][k] != v {
				t.Errorf("%s[%s] = %q, want %q", mode, k, pair[0][k], v)
			}
		}
	}

	// Theme and font pass straight through and make the skin non-zero on
	// their own.
	cfg = &config.Config{Skin: config.SkinConfig{Theme: "dark", Font: "'JetBrains Mono', monospace", FontURL: "https://fonts.example/mono.css"}}
	got = skinFromConfig(cfg)
	if got.IsZero() || got.Theme != "dark" || got.Font != "'JetBrains Mono', monospace" || got.FontURL != "https://fonts.example/mono.css" || got.Logo != "" {
		t.Errorf("theme+font: %+v", got)
	}

	// Favicon only, no logo: the favicon URL is set, the logo is not.
	cfg = &config.Config{Skin: config.SkinConfig{Favicon: "/data/icon.ico"}}
	got = skinFromConfig(cfg)
	if got.Logo != "" || got.Favicon != "/skin/favicon" {
		t.Errorf("favicon-only: %+v", got)
	}
}

func TestAPIMetaIncludesSkin(t *testing.T) {
	cfg := &config.Config{Name: "Test", Skin: config.SkinConfig{Title: "Forge", Light: config.SkinPalette{Accent: "#abc"}}}
	ctx := config.WithContext(context.Background(), cfg)
	rec := httptest.NewRecorder()
	apiMeta(rec, httptest.NewRequest(http.MethodGet, "/api/v1/meta", nil).WithContext(ctx))
	body := rec.Body.String()
	for _, want := range []string{`"name":"Test"`, `"title":"Forge"`, `"--color-raspberry":"#abc"`} {
		if !strings.Contains(body, want) {
			t.Errorf("meta body %s missing %s", body, want)
		}
	}
}
