package config

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/matryer/is"
)

func TestTenantsParseFromFile(t *testing.T) {
	is := is.New(t)
	td := t.TempDir()
	p := writeSkinConfig(t, td, `
skin:
  title: "Bare"
tenants:
  - hosts: ["Code.Example.COM", "example.internal:8443"]
    prefix: "/example"
    skin:
      title: "Example Code"
      logo: "skin/example/logo.svg"
      light:
        accent: "#2563eb"
  - hosts: ["smithy.test"]
    prefix: "smithy/"
`)
	cfg := &Config{DataPath: td}
	is.NoErr(parseFile(cfg, p))
	is.Equal(len(cfg.Tenants), 2)

	ex := cfg.Tenants[0]
	is.Equal(ex.Hosts, []string{"code.example.com", "example.internal"}) // lowercased, port stripped
	is.Equal(ex.Prefix, "example/")                                      // normalized to one trailing slash
	is.Equal(ex.Skin.Title, "Example Code")
	is.Equal(ex.Skin.Logo, filepath.Join(td, "skin", "example", "logo.svg"))
	is.Equal(ex.Skin.Light.Accent, "#2563eb")
	is.Equal(cfg.Tenants[1].Prefix, "smithy/")
	is.Equal(cfg.Skin.Title, "Bare") // the top-level skin is untouched

	// Validate runs once per config source; a second pass must be a no-op.
	is.NoErr(cfg.Validate())
	is.Equal(cfg.Tenants[0].Prefix, "example/")
	is.Equal(cfg.Tenants[0].Skin.Logo, filepath.Join(td, "skin", "example", "logo.svg"))
}

func TestTenantForHost(t *testing.T) {
	is := is.New(t)
	cfg := &Config{DataPath: t.TempDir(), Tenants: []TenantConfig{
		{Hosts: []string{"code.example.com"}, Prefix: "example/"},
		{Hosts: []string{"smithy.test", "code.smithy.test"}, Prefix: "smithy/"},
	}}
	is.NoErr(cfg.Validate())

	is.Equal(cfg.TenantForHost("code.example.com").Prefix, "example/")
	is.Equal(cfg.TenantForHost("CODE.EXAMPLE.COM:443").Prefix, "example/")
	is.Equal(cfg.TenantForHost("code.example.com.").Prefix, "example/")
	is.Equal(cfg.TenantForHost("code.smithy.test").Prefix, "smithy/")
	is.True(cfg.TenantForHost("code.bcc.sh") == nil)
	is.True(cfg.TenantForHost("") == nil)
	is.True(cfg.TenantForHost("example.com") == nil) // no suffix matching

	ex := cfg.TenantForHost("code.example.com")
	is.True(ex.Allows("example/foo"))
	is.True(ex.Allows("example/deeper/foo"))
	is.True(!ex.Allows("examples/foo"))
	is.True(!ex.Allows("smithy/foo"))
	is.True(!ex.Allows("example"))
	var none *TenantConfig
	is.True(none.Allows("anything/at/all"))
}

func TestNormalizeHost(t *testing.T) {
	cases := map[string]string{
		"code.example.com":      "code.example.com",
		"Code.Example.com:8443": "code.example.com",
		" code.example.com. ":   "code.example.com",
		"localhost:23232":       "localhost",
		"[::1]:23232":           "[::1]",
		"[::1]":                 "[::1]",
		"10.115.0.54:23232":     "10.115.0.54",
		"":                      "",
	}
	for in, want := range cases {
		if got := NormalizeHost(in); got != want {
			t.Errorf("NormalizeHost(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestTenantsRejectBadConfig(t *testing.T) {
	td := t.TempDir()
	cases := map[string]struct {
		cfg  []TenantConfig
		want string
	}{
		"no hosts": {
			[]TenantConfig{{Prefix: "a/"}},
			"tenants[0].hosts: at least one host",
		},
		"bad host": {
			[]TenantConfig{{Hosts: []string{"http://x"}, Prefix: "a/"}},
			"tenants[0].hosts[0]",
		},
		"no prefix": {
			[]TenantConfig{{Hosts: []string{"a.test"}}},
			"tenants[0].prefix",
		},
		"slash-only prefix": {
			[]TenantConfig{{Hosts: []string{"a.test"}, Prefix: "/"}},
			"tenants[0].prefix",
		},
		"duplicate host": {
			[]TenantConfig{
				{Hosts: []string{"a.test"}, Prefix: "a/"},
				{Hosts: []string{"A.TEST"}, Prefix: "b/"},
			},
			"tenants[1].hosts[0]: \"a.test\" is already used by tenants[0]",
		},
		"duplicate prefix": {
			[]TenantConfig{
				{Hosts: []string{"a.test"}, Prefix: "a/"},
				{Hosts: []string{"b.test"}, Prefix: "/a"},
			},
			"tenants[1].prefix: \"a/\" is already used by tenants[0]",
		},
		"bad skin color": {
			[]TenantConfig{{Hosts: []string{"a.test"}, Prefix: "a/", Skin: SkinConfig{Dark: SkinPalette{Accent: "blue"}}}},
			"tenants[0].skin.dark.accent: invalid color \"blue\"",
		},
		"skin logo outside data dir": {
			[]TenantConfig{{Hosts: []string{"a.test"}, Prefix: "a/", Skin: SkinConfig{Logo: "../etc/logo.svg"}}},
			"tenants[0].skin.logo",
		},
	}
	for name, c := range cases {
		cfg := &Config{DataPath: td, Tenants: c.cfg}
		err := cfg.Validate()
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %v, want error containing %q", name, err, c.want)
		}
	}
}

func TestTenantsNotSettableFromEnv(t *testing.T) {
	// Tenants are a YAML-only list; the env parser must ignore the field
	// rather than fail on it.
	is := is.New(t)
	cfg := &Config{DataPath: t.TempDir(), Tenants: []TenantConfig{{Hosts: []string{"a.test"}, Prefix: "a/"}}}
	is.NoErr(parseEnv(cfg))
	is.Equal(len(cfg.Tenants), 1)
}

func TestConfigTemplateMentionsTenants(t *testing.T) {
	is := is.New(t)
	cfg := DefaultConfig()
	is.True(strings.Contains(newConfigFile(cfg), "#tenants:"))
}
