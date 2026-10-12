package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/soft-serve/pkg/config"
	"github.com/gorilla/mux"
)

// tenantTestConfig is an instance with its own skin plus two tenants, one of
// which has a logo file on disk.
func tenantTestConfig(t *testing.T) *config.Config {
	t.Helper()
	td := t.TempDir()
	for _, p := range []string{"skin/logo.svg", "skin/example/logo.svg"} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(td, p)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(td, p), []byte("<svg>"+p+"</svg>"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cfg := &config.Config{
		Name:     "Bare",
		DataPath: td,
		Skin:     config.SkinConfig{Title: "Bare Forge", Logo: "skin/logo.svg", Light: config.SkinPalette{Accent: "#111"}},
		Tenants: []config.TenantConfig{
			{
				Hosts:  []string{"code.example.com"},
				Prefix: "example/",
				Skin:   config.SkinConfig{Title: "Example Code", Logo: "skin/example/logo.svg", Dark: config.SkinPalette{Accent: "#222"}},
			},
			{Hosts: []string{"smithy.test"}, Prefix: "smithy/"},
		},
	}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	return cfg
}

// tenantRouter is the API meta route plus the skin routes, behind the same
// context and tenant plumbing the real server uses.
func tenantRouter(t *testing.T, cfg *config.Config) http.Handler {
	t.Helper()
	ctx := config.WithContext(context.Background(), cfg)
	r := mux.NewRouter()
	r.HandleFunc("/api/v1/meta", apiMeta)
	SkinController(ctx, r)
	r.PathPrefix("/").HandlerFunc(renderNotFound)
	return withTestContext(cfg, r)
}

func get(h http.Handler, host, path string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Host = host
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestTenantHandler_ResolvesFromHost(t *testing.T) {
	cfg := tenantTestConfig(t)
	var seen *config.TenantConfig
	h := NewTenantHandler(cfg)(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		seen = tenantFromContext(r.Context())
	}))
	cases := map[string]string{
		"code.example.com":      "example/",
		"CODE.EXAMPLE.COM:8443": "example/",
		"smithy.test":           "smithy/",
		"code.bcc.sh":           "",
		"example.com":           "",
		"":                      "",
	}
	for host, want := range cases {
		seen = nil
		get(h, host, "/")
		got := ""
		if seen != nil {
			got = seen.Prefix
		}
		if got != want {
			t.Errorf("Host %q resolved to prefix %q, want %q", host, got, want)
		}
	}

	// With no tenants configured the middleware is a pass-through.
	plain := &config.Config{}
	passthrough := NewTenantHandler(plain)(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		seen = tenantFromContext(r.Context())
	}))
	get(passthrough, "code.example.com", "/")
	if seen != nil {
		t.Errorf("no tenants configured but one resolved: %+v", seen)
	}
}

func TestTenantAllows(t *testing.T) {
	cfg := tenantTestConfig(t)
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	if !tenantAllows(req, "anything/goes") {
		t.Error("no tenant in context must allow every repo")
	}
	req = req.WithContext(withTenant(req.Context(), &cfg.Tenants[0]))
	if !tenantAllows(req, "example/foo") || tenantAllows(req, "other/foo") || tenantAllows(req, "example") {
		t.Error("tenant prefix not enforced")
	}
}

func TestAPIMeta_PerTenant(t *testing.T) {
	h := tenantRouter(t, tenantTestConfig(t))

	type meta struct {
		Name   string          `json:"name"`
		Skin   json.RawMessage `json:"skin"`
		Tenant *tenantMeta     `json:"tenant"`
	}
	decode := func(rec *httptest.ResponseRecorder) meta {
		var m meta
		if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
			t.Fatalf("bad meta json %s: %v", rec.Body.String(), err)
		}
		return m
	}

	bare := decode(get(h, "code.bcc.sh", "/api/v1/meta"))
	if bare.Tenant != nil || !strings.Contains(string(bare.Skin), `"title":"Bare Forge"`) || !strings.Contains(string(bare.Skin), `"--color-raspberry":"#111"`) {
		t.Errorf("bare host meta = %+v %s", bare.Tenant, bare.Skin)
	}
	if strings.Contains(string(bare.Skin), "#222") {
		t.Errorf("bare host leaked a tenant color: %s", bare.Skin)
	}

	ex := decode(get(h, "Code.Example.com:443", "/api/v1/meta"))
	if ex.Name != "Bare" {
		t.Errorf("instance name should stay %q, got %q", "Bare", ex.Name)
	}
	if ex.Tenant == nil || ex.Tenant.Prefix != "example/" || ex.Tenant.Host != "code.example.com" {
		t.Errorf("tenant meta = %+v", ex.Tenant)
	}
	if !strings.Contains(string(ex.Skin), `"title":"Example Code"`) || !strings.Contains(string(ex.Skin), `"--color-raspberry":"#222"`) || strings.Contains(string(ex.Skin), "#111") {
		t.Errorf("tenant skin = %s", ex.Skin)
	}

	// A tenant without a skin block gets the stock look, not the instance's.
	sm := decode(get(h, "smithy.test", "/api/v1/meta"))
	if sm.Tenant == nil || sm.Tenant.Prefix != "smithy/" || string(sm.Skin) != "{}" {
		t.Errorf("skinless tenant meta = %+v skin=%s", sm.Tenant, sm.Skin)
	}
}

func TestSkinFiles_PerTenant(t *testing.T) {
	h := tenantRouter(t, tenantTestConfig(t))

	if rec := get(h, "code.bcc.sh", "/skin/logo"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "skin/logo.svg") {
		t.Errorf("bare logo: %d %s", rec.Code, rec.Body.String())
	}
	if rec := get(h, "code.example.com", "/skin/logo"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "skin/example/logo.svg") {
		t.Errorf("tenant logo: %d %s", rec.Code, rec.Body.String())
	}
	// Favicon falls back to the tenant's own logo, never the instance's.
	if rec := get(h, "code.example.com", "/skin/favicon"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "skin/example/logo.svg") {
		t.Errorf("tenant favicon: %d %s", rec.Code, rec.Body.String())
	}
	// A tenant with no skin has no images, even though the instance does.
	for _, p := range []string{"/skin/logo", "/skin/favicon"} {
		if rec := get(h, "smithy.test", p); rec.Code != http.StatusNotFound {
			t.Errorf("skinless tenant %s: %d, want 404", p, rec.Code)
		}
	}
}

func TestSkinResolver_CachesPerTenant(t *testing.T) {
	cfg := tenantTestConfig(t)
	resolve := skinResolver(cfg)

	bare := httptest.NewRequest(http.MethodGet, "/", nil)
	ex := bare.WithContext(withTenant(bare.Context(), &cfg.Tenants[0]))
	sm := bare.WithContext(withTenant(bare.Context(), &cfg.Tenants[1]))

	if resolve(bare).Title != "Bare Forge" || resolve(ex).Title != "Example Code" || !resolve(sm).IsZero() {
		t.Errorf("wrong skins: %+v %+v %+v", resolve(bare), resolve(ex), resolve(sm))
	}
	// Same pointer for the same tenant, so the page handler's cache hits.
	if resolve(ex) != resolve(ex) || resolve(bare) != resolve(bare) || resolve(ex) == resolve(bare) {
		t.Error("resolver should return one stable *Skin per tenant")
	}
}
