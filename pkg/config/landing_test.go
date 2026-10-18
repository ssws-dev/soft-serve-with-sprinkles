package config

import (
	"strings"
	"testing"

	"github.com/matryer/is"
)

func TestLandingParsesFromFile(t *testing.T) {
	is := is.New(t)
	td := t.TempDir()
	p := writeSkinConfig(t, td, `
tenants:
  - hosts: ["example.test"]
    prefix: "example/"
    landing:
      repo: "/example/site.git"
      path: "./docs/landing.md"
      ref: " main "
      hide_repos: true
  - hosts: ["smithy.test"]
    prefix: "smithy/"
`)
	cfg := &Config{DataPath: td}
	is.NoErr(parseFile(cfg, p))

	l := cfg.Tenants[0].Landing
	is.True(l != nil)
	is.Equal(l.Repo, "example/site")    // sanitized like every other repo name
	is.Equal(l.Path, "docs/landing.md") // cleaned
	is.Equal(l.Ref, "main")
	is.True(l.HideRepos)
	is.True(cfg.Tenants[1].Landing == nil) // absent stays absent

	// Validate runs once per config source; a second pass must be a no-op.
	is.NoErr(cfg.Validate())
	is.Equal(cfg.Tenants[0].Landing.Repo, "example/site")
	is.Equal(cfg.Tenants[0].Landing.Path, "docs/landing.md")
}

func TestLandingDefaults(t *testing.T) {
	is := is.New(t)
	cfg := &Config{DataPath: t.TempDir(), Tenants: []TenantConfig{
		{Hosts: []string{"a.test"}, Prefix: "a/", Landing: &LandingConfig{Repo: "a/site"}},
	}}
	is.NoErr(cfg.Validate())
	l := cfg.Tenants[0].Landing
	is.Equal(l.Path, "") // README lookup
	is.Equal(l.Ref, "")  // HEAD
	is.True(!l.HideRepos)
}

func TestLandingRejectsBadConfig(t *testing.T) {
	td := t.TempDir()
	tenant := func(l *LandingConfig) []TenantConfig {
		return []TenantConfig{{Hosts: []string{"a.test"}, Prefix: "a/", Landing: l}}
	}
	cases := map[string]struct {
		cfg  []TenantConfig
		want string
	}{
		"no repo": {
			tenant(&LandingConfig{}),
			"tenants[0].landing.repo: a repository inside \"a/\" is required",
		},
		"repo outside prefix": {
			tenant(&LandingConfig{Repo: "b/site"}),
			"tenants[0].landing.repo: \"b/site\" is outside this tenant's prefix \"a/\"",
		},
		"prefix lookalike": {
			tenant(&LandingConfig{Repo: "ab/site"}),
			"tenants[0].landing.repo",
		},
		"invalid repo name": {
			tenant(&LandingConfig{Repo: "a/bad name"}),
			"tenants[0].landing.repo",
		},
		"absolute path": {
			tenant(&LandingConfig{Repo: "a/site", Path: "/etc/passwd"}),
			"tenants[0].landing.path",
		},
		"path escaping the repo": {
			tenant(&LandingConfig{Repo: "a/site", Path: "docs/../../x.md"}),
			"tenants[0].landing.path",
		},
		"dot path": {
			tenant(&LandingConfig{Repo: "a/site", Path: "."}),
			"tenants[0].landing.path",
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

func TestConfigTemplateMentionsLanding(t *testing.T) {
	is := is.New(t)
	is.True(strings.Contains(newConfigFile(DefaultConfig()), "landing:"))
}
