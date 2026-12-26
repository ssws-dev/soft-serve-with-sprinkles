package webui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func req(method, target, accept string) *http.Request {
	r := httptest.NewRequest(method, target, nil)
	if accept != "" {
		r.Header.Set("Accept", accept)
	}
	return r
}

func TestIsUIRequest_GitTrafficFallsThrough(t *testing.T) {
	// Even with a browser Accept header, anything carrying git protocol markers
	// must fall through to the Git controller.
	gitPaths := []string{
		"/foo/info/refs?service=git-upload-pack",
		"/foo/git-upload-pack",
		"/foo/git-receive-pack",
		"/foo/git-upload-archive",
		"/foo/HEAD",
		"/foo/objects/info/packs",
		"/foo/objects/pack/pack-deadbeef.pack",
		"/foo/info/lfs/objects/batch",
		"/foo?go-get=1",
	}
	for _, p := range gitPaths {
		if IsUIRequest(req(http.MethodGet, p, "text/html")) {
			t.Errorf("git path %q should NOT be claimed by the web UI", p)
		}
	}
}

func TestIsUIRequest_Navigations(t *testing.T) {
	cases := []struct {
		name   string
		method string
		path   string
		accept string
		want   bool
	}{
		{"root always", http.MethodGet, "/", "", true},
		{"browser deep link", http.MethodGet, "/repos/owner/name", "text/html", true},
		{"head root", http.MethodHead, "/", "text/html", true},
		{"non-GET", http.MethodPost, "/", "text/html", false},
		{"non-html client unknown path", http.MethodGet, "/repos/owner/name", "application/json", false},
	}
	for _, c := range cases {
		if got := IsUIRequest(req(c.method, c.path, c.accept)); got != c.want {
			t.Errorf("%s: IsUIRequest(%s %s, Accept=%q) = %v, want %v",
				c.name, c.method, c.path, c.accept, got, c.want)
		}
	}
}

// TestHandler_ServesHome passes whether or not a real frontend build is
// embedded: both the placeholder and the built index.html are HTML served at /.
func TestHandler_ServesHome(t *testing.T) {
	rec := httptest.NewRecorder()
	Handler(nil).ServeHTTP(rec, req(http.MethodGet, "/", "text/html"))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "text/html") {
		t.Fatalf("Content-Type = %q, want text/html", ct)
	}
	if !strings.Contains(rec.Body.String(), "Sprinkles") {
		t.Fatalf("home page body missing expected content")
	}
}

func TestInjectSkin(t *testing.T) {
	html := []byte("<!doctype html><html><head><meta charset=\"UTF-8\" /><!--skin--><script>var t</script></head><body></body></html>")

	// An empty skin leaves the page byte-for-byte alone, marker included.
	for _, s := range []*Skin{nil, {}, {Light: map[string]string{}}} {
		if got := injectSkin(html, s); string(got) != string(html) {
			t.Errorf("empty skin %+v changed the page: %s", s, got)
		}
	}

	skin := &Skin{
		Title: "A </script><b>",
		Logo:  "/skin/logo",
		Light: map[string]string{"--color-raspberry": "#123456"},
	}
	got := string(injectSkin(html, skin))
	if strings.Contains(got, skinMarker) {
		t.Errorf("marker not replaced: %s", got)
	}
	// The skin script must land before the theme script so the theme script
	// can read it, and the title must be escaped so it cannot end the script.
	i := strings.Index(got, "window.__SKIN__=")
	j := strings.Index(got, "<script>var t</script>")
	if i < 0 || j < 0 || i > j {
		t.Fatalf("skin script missing or after the theme script: %s", got)
	}
	if strings.Contains(got, "A </script><b>") {
		t.Errorf("title not escaped: %s", got)
	}
	if !strings.Contains(got, `"--color-raspberry":"#123456"`) || !strings.Contains(got, `"logo":"/skin/logo"`) {
		t.Errorf("skin fields missing: %s", got)
	}

	// Without a marker the script goes right after <head>.
	noMarker := []byte("<html><head><script>var t</script></head></html>")
	got = string(injectSkin(noMarker, skin))
	if !strings.HasPrefix(got, "<html><head><script>window.__SKIN__=") {
		t.Errorf("fallback placement wrong: %s", got)
	}
}

func TestSkinIsZero(t *testing.T) {
	if !(&Skin{}).IsZero() || !(*Skin)(nil).IsZero() {
		t.Error("empty skin should be zero")
	}
	for _, s := range []*Skin{{Title: "x"}, {Logo: "/l"}, {Favicon: "/f"}, {Light: map[string]string{"a": "b"}}, {Dark: map[string]string{"a": "b"}}, {Theme: "dark"}, {Font: "monospace"}, {FontURL: "https://f/x.css"}} {
		if s.IsZero() {
			t.Errorf("%+v should not be zero", s)
		}
	}
}

// TestHandler_SkinPerRequest checks that the page handler asks the resolver
// per request and serves a differently skinned index.html per answer. It
// needs a real embedded build to see the injection, so it skips without one.
func TestHandler_SkinPerRequest(t *testing.T) {
	if len(indexHTML) == 0 {
		t.Skip("no frontend build embedded")
	}
	a := &Skin{Title: "Tenant A"}
	b := &Skin{Title: "Tenant B"}
	h := Handler(func(r *http.Request) *Skin {
		switch r.Host {
		case "a.test":
			return a
		case "b.test":
			return b
		}
		return nil
	})
	body := func(host string) string {
		r := req(http.MethodGet, "/", "text/html")
		r.Host = host
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		return rec.Body.String()
	}
	if got := body("a.test"); !strings.Contains(got, `"title":"Tenant A"`) || strings.Contains(got, "Tenant B") {
		t.Errorf("a.test page wrong: %.200s", got)
	}
	if got := body("b.test"); !strings.Contains(got, `"title":"Tenant B"`) || strings.Contains(got, "Tenant A") {
		t.Errorf("b.test page wrong: %.200s", got)
	}
	if got := body("bare.test"); strings.Contains(got, "window.__SKIN__=") {
		t.Errorf("bare page should carry no skin: %.200s", got)
	}
	// Second request for the same tenant hits the cache and is identical.
	if body("a.test") != body("a.test") {
		t.Error("cached page differs between requests")
	}
}

// The inlined script is JSON: a font (or title) can never close the script
// tag, whatever the config validation let through.
func TestInjectSkin_EscapesScriptClose(t *testing.T) {
	html := []byte("<head><!--skin--></head>")
	out := string(injectSkin(html, &Skin{Font: "x</script><script>alert(1)", Theme: "dark"}))
	if strings.Count(out, "</script>") != 1 || !strings.Contains(out, `\u003c/script`) {
		t.Errorf("unsafe injection: %s", out)
	}
	if !strings.Contains(out, `"theme":"dark"`) {
		t.Errorf("theme missing: %s", out)
	}
}

func TestInjectSkin_Scripts(t *testing.T) {
	page := []byte("<!doctype html><html><head><!--skin--><script>var t</script></head><body></body></html>")

	// Scripts alone: the tag is written, and window.__SKIN__ is not, since
	// there is no look to carry.
	only := &Skin{Scripts: []Script{{
		Src:   "https://stats.example.com/js/script.js?a=1&b=2",
		Attrs: map[string]string{"data-domain": `a.test"><img src=x>`, "data-api": "/e"},
	}}}
	if only.IsZero() {
		t.Fatal("a skin with only scripts must not count as empty")
	}
	got := string(injectSkin(page, only))
	want := `<script defer src="https://stats.example.com/js/script.js?a=1&amp;b=2" data-api="/e" data-domain="a.test&#34;&gt;&lt;img src=x&gt;"></script>` + "\n</head>"
	if !strings.Contains(got, want) {
		t.Errorf("script tag wrong:\n got %s\nwant …%s", got, want)
	}
	if strings.Contains(got, "window.__SKIN__") {
		t.Errorf("look script written for a scripts-only skin: %s", got)
	}
	if strings.Count(got, "<img") != 0 {
		t.Errorf("attribute value escaped the tag: %s", got)
	}

	// With a look too, both are there, and the scripts stay out of the JSON.
	both := &Skin{Title: "X", Scripts: only.Scripts}
	got = string(injectSkin(page, both))
	if !strings.Contains(got, `window.__SKIN__={"title":"X"}`) || !strings.Contains(got, `<script defer src="https://stats.example.com`) {
		t.Errorf("look or script missing: %s", got)
	}

	// No scripts configured: no external script tag at all.
	got = string(injectSkin(page, &Skin{Title: "X"}))
	if strings.Contains(got, "<script defer") {
		t.Errorf("script tag without configuration: %s", got)
	}
}
