package web

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/charmbracelet/soft-serve/pkg/config"
	"github.com/gorilla/mux"
)

// The landing endpoint's repo-reading path is covered end to end by
// testscript/testdata/landing.txtar (it needs a real backend). These cover
// what the handler decides before touching a repository, and the meta flag
// the SPA keys off.
func TestLanding_NotConfigured(t *testing.T) {
	cfg := &config.Config{DataPath: t.TempDir(), Tenants: []config.TenantConfig{
		{Hosts: []string{"plain.test"}, Prefix: "plain/"},
		{Hosts: []string{"landing.test"}, Prefix: "landing/", Landing: &config.LandingConfig{Repo: "landing/site", HideRepos: true}},
	}}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	ctx := config.WithContext(context.Background(), cfg)
	r := mux.NewRouter()
	r.HandleFunc("/api/v1/meta", apiMeta)
	r.HandleFunc("/api/v1/landing", apiLanding)
	SkinController(ctx, r)
	h := withTestContext(cfg, r)

	// No tenant, or a tenant without a landing block: 404 before any backend
	// lookup (there is no backend in this context).
	for _, host := range []string{"code.bcc.sh", "plain.test"} {
		if rec := get(h, host, "/api/v1/landing"); rec.Code != http.StatusNotFound {
			t.Errorf("%s: landing = %d, want 404", host, rec.Code)
		}
	}

	type meta struct {
		Tenant *tenantMeta `json:"tenant"`
	}
	decode := func(host string) meta {
		rec := get(h, host, "/api/v1/meta")
		var m meta
		if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
			t.Fatalf("%s: bad meta json %s: %v", host, rec.Body.String(), err)
		}
		return m
	}
	if m := decode("plain.test"); m.Tenant == nil || m.Tenant.Landing != nil {
		t.Errorf("plain tenant meta = %+v, want no landing", m.Tenant)
	}
	if m := decode("landing.test"); m.Tenant == nil || m.Tenant.Landing == nil || !m.Tenant.Landing.HideRepos {
		t.Errorf("landing tenant meta = %+v, want landing{hide_repos:true}", m.Tenant)
	}
	if m := decode("code.bcc.sh"); m.Tenant != nil {
		t.Errorf("bare host meta = %+v, want no tenant", m.Tenant)
	}
}
