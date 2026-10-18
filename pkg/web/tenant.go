package web

import (
	"context"
	"net/http"

	"github.com/charmbracelet/soft-serve/pkg/config"
	"github.com/charmbracelet/soft-serve/pkg/webui"
)

// Tenants ("white-label lite"). A request's Host header selects at most one
// tenant from config `tenants:`; the tenant then decides the skin the page
// wears and which repositories exist as far as that host is concerned.
// Everything else — users, keys, access levels, SSH — is instance-wide.

type tenantCtxKey struct{}

// withTenant stores the tenant (possibly nil, the bare instance) in ctx.
func withTenant(ctx context.Context, t *config.TenantConfig) context.Context {
	return context.WithValue(ctx, tenantCtxKey{}, t)
}

// tenantFromContext returns the request's tenant, or nil for the bare instance.
func tenantFromContext(ctx context.Context) *config.TenantConfig {
	t, _ := ctx.Value(tenantCtxKey{}).(*config.TenantConfig)
	return t
}

// NewTenantHandler resolves the tenant from the Host header and stores it in
// the request context. Proxies in front of the instance must pass the
// original Host through (Caddy and cloudflared do by default).
func NewTenantHandler(cfg *config.Config) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		if len(cfg.Tenants) == 0 {
			return next
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if t := cfg.TenantForHost(r.Host); t != nil {
				r = r.WithContext(withTenant(r.Context(), t))
			}
			next.ServeHTTP(w, r)
		})
	}
}

// tenantAllows reports whether the request's tenant may see the named
// repository. Callers answer 404 when it may not, so a white-labeled host
// never reveals another project's repositories — public or not.
func tenantAllows(r *http.Request, repo string) bool {
	return tenantFromContext(r.Context()).Allows(repo)
}

// requestSkinConfig returns the skin block that applies to the request: the
// tenant's, or the instance's.
func requestSkinConfig(r *http.Request) config.SkinConfig {
	if t := tenantFromContext(r.Context()); t != nil {
		return t.Skin
	}
	if cfg := config.FromContext(r.Context()); cfg != nil {
		return cfg.Skin
	}
	return config.SkinConfig{}
}

// tenantMeta is the tenant object GET /api/v1/meta returns on a tenant host:
// the host that matched and the repository prefix it sees.
type tenantMeta struct {
	Host   string `json:"host"`
	Prefix string `json:"prefix"`
	// Landing is present when the tenant has a landing page to fetch from
	// GET /api/v1/landing.
	Landing *landingMeta `json:"landing,omitempty"`
}

// requestTenantMeta returns the meta object for the request's tenant, or nil.
func requestTenantMeta(r *http.Request) *tenantMeta {
	t := tenantFromContext(r.Context())
	if t == nil {
		return nil
	}
	m := &tenantMeta{Host: config.NormalizeHost(r.Host), Prefix: t.Prefix}
	if t.Landing != nil {
		m.Landing = &landingMeta{HideRepos: t.Landing.HideRepos}
	}
	return m
}

// skinResolver builds the function the embedded SPA handler calls per
// request. Skins are translated once per tenant here so the page handler can
// cache the injected index.html by *webui.Skin.
func skinResolver(cfg *config.Config) func(*http.Request) *webui.Skin {
	base := skinOf(cfg.Skin)
	byTenant := make(map[*config.TenantConfig]*webui.Skin, len(cfg.Tenants))
	for i := range cfg.Tenants {
		t := &cfg.Tenants[i]
		byTenant[t] = skinOf(t.Skin)
	}
	return func(r *http.Request) *webui.Skin {
		if t := tenantFromContext(r.Context()); t != nil {
			if s, ok := byTenant[t]; ok {
				return s
			}
			return skinOf(t.Skin)
		}
		return base
	}
}
