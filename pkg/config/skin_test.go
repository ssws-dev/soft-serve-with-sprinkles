package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/matryer/is"
)

func writeSkinConfig(t *testing.T, dir, body string) string {
	t.Helper()
	p := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestSkinDefaultsAreEmpty(t *testing.T) {
	is := is.New(t)
	cfg := DefaultConfig()
	cfg.DataPath = t.TempDir()
	is.NoErr(cfg.Validate())
	is.Equal(cfg.Skin, SkinConfig{})
}

func TestSkinParsesFromFile(t *testing.T) {
	is := is.New(t)
	td := t.TempDir()
	p := writeSkinConfig(t, td, `
skin:
  title: "Middlefork Code"
  logo: "skin/logo.svg"
  favicon: "skin/favicon.png"
  light:
    accent: "#123456"
    surface: "#fff"
  dark:
    accent: "#abcdef"
    info: "#0f0"
`)
	cfg := &Config{DataPath: td}
	is.NoErr(parseFile(cfg, p))
	is.Equal(cfg.Skin.Title, "Middlefork Code")
	is.Equal(cfg.Skin.Logo, filepath.Join(td, "skin", "logo.svg"))
	is.Equal(cfg.Skin.Favicon, filepath.Join(td, "skin", "favicon.png"))
	is.Equal(cfg.Skin.Light.Accent, "#123456")
	is.Equal(cfg.Skin.Light.Surface, "#fff")
	is.Equal(cfg.Skin.Light.SurfaceAlt, "")
	is.Equal(cfg.Skin.Dark.Accent, "#abcdef")
	is.Equal(cfg.Skin.Dark.Info, "#0f0")

	// Validate runs once per config source; a second pass must not re-join
	// the already-absolute path onto the data dir.
	is.NoErr(cfg.Validate())
	is.Equal(cfg.Skin.Logo, filepath.Join(td, "skin", "logo.svg"))
}

func TestSkinParsesFromEnv(t *testing.T) {
	is := is.New(t)
	td := t.TempDir()
	for k, v := range map[string]string{
		"SOFT_SERVE_DATA_PATH":             td,
		"SOFT_SERVE_SKIN_TITLE":            "Env Forge",
		"SOFT_SERVE_SKIN_LOGO":             "logo.webp",
		"SOFT_SERVE_SKIN_LIGHT_ACCENT":     "#ff0000",
		"SOFT_SERVE_SKIN_DARK_SURFACE":     "#000000",
		"SOFT_SERVE_SKIN_DARK_SURFACE_ALT": "#111111",
	} {
		is.NoErr(os.Setenv(k, v))
		k := k
		t.Cleanup(func() { is.NoErr(os.Unsetenv(k)) })
	}
	cfg := DefaultConfig()
	is.NoErr(cfg.ParseEnv())
	is.Equal(cfg.Skin.Title, "Env Forge")
	is.Equal(cfg.Skin.Logo, filepath.Join(td, "logo.webp"))
	is.Equal(cfg.Skin.Light.Accent, "#ff0000")
	is.Equal(cfg.Skin.Dark.Surface, "#000000")
	is.Equal(cfg.Skin.Dark.SurfaceAlt, "#111111")
}

func TestSkinRejectsBadColor(t *testing.T) {
	cases := map[string]string{
		"skin.light.accent":     "skin:\n  light:\n    accent: \"red\"\n",
		"skin.dark.surface_alt": "skin:\n  dark:\n    surface_alt: \"#12345\"\n",
		"skin.light.ok":         "skin:\n  light:\n    ok: \"123456\"\n",
		"skin.dark.info":        "skin:\n  dark:\n    info: \"#gggggg\"\n",
	}
	for key, body := range cases {
		td := t.TempDir()
		p := writeSkinConfig(t, td, body)
		cfg := &Config{DataPath: td}
		err := parseFile(cfg, p)
		if err == nil {
			t.Errorf("%s: expected an error, got nil", key)
			continue
		}
		if !strings.Contains(err.Error(), key) || !strings.Contains(err.Error(), "invalid color") {
			t.Errorf("%s: error %q should name the key and say invalid color", key, err)
		}
	}
}

func TestSkinRejectsPathOutsideDataDir(t *testing.T) {
	td := t.TempDir()
	outside := filepath.Join(filepath.Dir(td), "elsewhere.svg")
	cases := map[string]string{
		"relative traversal": "../elsewhere.svg",
		"nested traversal":   "skin/../../elsewhere.svg",
		"absolute outside":   outside,
		"system file":        "/etc/passwd.svg",
	}
	for name, path := range cases {
		cfg := &Config{DataPath: td, Skin: SkinConfig{Logo: path}}
		err := cfg.Validate()
		if err == nil {
			t.Errorf("%s (%q): expected an error, got nil", name, path)
			continue
		}
		if !strings.Contains(err.Error(), "skin.logo") || !strings.Contains(err.Error(), "outside the data directory") {
			t.Errorf("%s: error %q should name skin.logo and say outside the data directory", name, err)
		}
	}

	// The data dir itself and its children are fine, including absolute ones.
	cfg := &Config{DataPath: td, Skin: SkinConfig{Favicon: filepath.Join(td, "deep", "icon.ico")}}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("absolute path inside data dir rejected: %v", err)
	}
}

func TestSkinRejectsUnsupportedImageType(t *testing.T) {
	td := t.TempDir()
	for _, path := range []string{"logo.html", "logo", "logo.svg.sh", "skin/logo.gif"} {
		cfg := &Config{DataPath: td, Skin: SkinConfig{Logo: path}}
		err := cfg.Validate()
		if err == nil || !strings.Contains(err.Error(), "skin.logo") {
			t.Errorf("%q: expected a skin.logo error, got %v", path, err)
		}
	}
	// Extension matching is case-insensitive.
	cfg := &Config{DataPath: td, Skin: SkinConfig{Logo: "LOGO.PNG"}}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("uppercase extension rejected: %v", err)
	}
}

func TestConfigFileTemplateMentionsSkin(t *testing.T) {
	s := newConfigFile(DefaultConfig())
	for _, want := range []string{"#skin:", "#  logo:", "#    accent:"} {
		if !strings.Contains(s, want) {
			t.Errorf("generated config.yaml missing %q", want)
		}
	}
}

func TestSkinThemeAndFont(t *testing.T) {
	is := is.New(t)
	td := t.TempDir()
	cfg := &Config{DataPath: td, Skin: SkinConfig{Theme: " Dark ", Font: " 'JetBrains Mono', ui-monospace, monospace "}}
	is.NoErr(cfg.Validate())
	is.Equal(cfg.Skin.Theme, "dark")                                     // normalized
	is.Equal(cfg.Skin.Font, "'JetBrains Mono', ui-monospace, monospace") // trimmed
	is.NoErr(cfg.Validate())                                             // idempotent

	for name, skin := range map[string]SkinConfig{
		"theme not a mode":   {Theme: "auto"},
		"font with braces":   {Font: "monospace; } body { display: none"},
		"font with url":      {Font: "url(http://x/y)"},
		"font with script":   {Font: "</script><script>alert(1)</script>"},
		"font too long":      {Font: strings.Repeat("a", 201)},
		"tenant theme wrong": {},
	} {
		cfg := &Config{DataPath: td, Skin: skin}
		if name == "tenant theme wrong" {
			cfg = &Config{DataPath: td, Tenants: []TenantConfig{{Hosts: []string{"a.test"}, Prefix: "a/", Skin: SkinConfig{Theme: "night"}}}}
		}
		err := cfg.Validate()
		want := "skin.theme"
		if strings.HasPrefix(name, "font") {
			want = "skin.font"
		}
		if name == "tenant theme wrong" {
			want = "tenants[0].skin.theme"
		}
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want error containing %q", name, err, want)
		}
	}
}

func TestSkinFontURL(t *testing.T) {
	is := is.New(t)
	td := t.TempDir()
	good := "https://fonts.googleapis.com/css2?family=JetBrains+Mono:wght@400;700&display=swap"
	cfg := &Config{DataPath: td, Skin: SkinConfig{FontURL: " " + good + " "}}
	is.NoErr(cfg.Validate())
	is.Equal(cfg.Skin.FontURL, good) // trimmed, otherwise untouched (query string intact)
	is.NoErr(cfg.Validate())         // idempotent
	is.NoErr((&Config{DataPath: td, Skin: SkinConfig{FontURL: "http://fonts.internal/mono.css"}}).Validate())

	for name, u := range map[string]string{
		"relative":   "/fonts/mono.css",
		"no host":    "https:///mono.css",
		"javascript": "javascript:alert(1)",
		"data":       "data:text/css,body{}",
		"ftp":        "ftp://x/y.css",
		"garbage":    "not a url",
	} {
		err := (&Config{DataPath: td, Skin: SkinConfig{FontURL: u}}).Validate()
		if err == nil || !strings.Contains(err.Error(), "skin.font_url") {
			t.Errorf("%s: got %v, want skin.font_url error", name, err)
		}
	}
	err := (&Config{DataPath: td, Tenants: []TenantConfig{{Hosts: []string{"a.test"}, Prefix: "a/", Skin: SkinConfig{FontURL: "nope"}}}}).Validate()
	if err == nil || !strings.Contains(err.Error(), "tenants[0].skin.font_url") {
		t.Errorf("tenant: got %v", err)
	}
}

func TestSkinScripts(t *testing.T) {
	is := is.New(t)
	td := t.TempDir()

	// Nothing is loaded unless asked for.
	is.Equal(len(DefaultConfig().Skin.Scripts), 0)

	p := writeSkinConfig(t, td, `
skin:
  scripts:
    - src: " https://stats.example.com/js/script.js "
      attrs: { data-domain: "code.example.com", data-api: "/api/event" }
tenants:
  - hosts: ["a.test"]
    prefix: "a/"
    skin:
      scripts:
        - src: "https://stats.example.com/js/script.js"
          attrs: { data-domain: "a.test" }
`)
	cfg := &Config{DataPath: td}
	is.NoErr(parseFile(cfg, p))
	is.NoErr(cfg.Validate())
	is.Equal(cfg.Skin.Scripts[0].Src, "https://stats.example.com/js/script.js")
	is.Equal(cfg.Skin.Scripts[0].Attrs["data-domain"], "code.example.com")
	is.Equal(cfg.Tenants[0].Skin.Scripts[0].Attrs["data-domain"], "a.test")
	is.NoErr(cfg.Validate()) // idempotent

	bad := map[string]SkinScript{
		"relative":      {Src: "/js/script.js"},
		"javascript":    {Src: "javascript:alert(1)"},
		"data url":      {Src: "data:text/javascript,alert(1)"},
		"empty":         {},
		"event handler": {Src: "https://x.test/s.js", Attrs: map[string]string{"onload": "alert(1)"}},
		"plain attr":    {Src: "https://x.test/s.js", Attrs: map[string]string{"integrity": "x"}},
		"attr markup":   {Src: "https://x.test/s.js", Attrs: map[string]string{`data-x"><script>`: "x"}},
		"upper attr":    {Src: "https://x.test/s.js", Attrs: map[string]string{"data-Domain": "x"}},
		"newline value": {Src: "https://x.test/s.js", Attrs: map[string]string{"data-domain": "a\nb"}},
		"long value":    {Src: "https://x.test/s.js", Attrs: map[string]string{"data-domain": strings.Repeat("a", 201)}},
	}
	for name, sc := range bad {
		err := (&Config{DataPath: td, Skin: SkinConfig{Scripts: []SkinScript{sc}}}).Validate()
		if err == nil || !strings.Contains(err.Error(), "skin.scripts[0]") {
			t.Errorf("%s: got %v, want a skin.scripts[0] error", name, err)
		}
	}

	many := make([]SkinScript, maxSkinScripts+1)
	for i := range many {
		many[i].Src = "https://x.test/s.js"
	}
	err := (&Config{DataPath: td, Skin: SkinConfig{Scripts: many}}).Validate()
	if err == nil || !strings.Contains(err.Error(), "skin.scripts") {
		t.Errorf("too many: got %v", err)
	}
}
