// Package webui serves the embedded "sprinkles" web interface (a React/Vite
// single-page app) from the same binary as the rest of Soft Serve.
//
// The frontend lives in ../../web and builds into ./dist, which is embedded
// below. Until the frontend is built, dist only contains .gitkeep and the
// handler serves a small placeholder page, so `go build` always works.
package webui

import (
	"bytes"
	"embed"
	"encoding/json"
	"html"
	"io/fs"
	"net/http"
	"path"
	"sort"
	"strings"
	"sync"
)

//go:embed all:dist
var distFS embed.FS

// ui is the embedded production build rooted at dist/.
var ui = func() fs.FS {
	sub, err := fs.Sub(distFS, "dist")
	if err != nil {
		// dist is embedded at compile time, so this can never fail.
		panic("webui: " + err.Error())
	}
	return sub
}()

// indexHTML is the SPA entry point, empty when no frontend build is embedded.
var indexHTML = func() []byte {
	b, _ := fs.ReadFile(ui, "index.html")
	return b
}()

// Skin is the per-instance look the server hands the SPA: a wordmark, logo
// and favicon URLs, and the CSS custom properties to set for each color mode.
// It is serialized into index.html as window.__SKIN__ so the first paint
// already wears it, and also returned by GET /api/v1/meta for the dev server
// (which serves its own index.html) and for anything else that wants it.
//
// Light and Dark are keyed by CSS variable name (e.g. "--color-raspberry"),
// so the page applies them without knowing what each one means.
type Skin struct {
	Title   string            `json:"title,omitempty"`
	Logo    string            `json:"logo,omitempty"`
	Favicon string            `json:"favicon,omitempty"`
	Light   map[string]string `json:"light,omitempty"`
	Dark    map[string]string `json:"dark,omitempty"`
	// Theme is the first-visit color mode ("light"/"dark"); empty follows
	// the OS. Font is a CSS font-family list for the whole UI.
	Theme string `json:"theme,omitempty"`
	Font  string `json:"font,omitempty"`
	// FontURL is a stylesheet (http(s)) the page loads before first paint.
	FontURL string `json:"font_url,omitempty"`
	// Scripts are extra script tags written into <head>, typically the
	// operator's own analytics. They are not part of window.__SKIN__ or the
	// meta API: the server writes the tags itself.
	Scripts []Script `json:"-"`
}

// Script is one external script tag: a URL and data-* attributes.
type Script struct {
	Src   string
	Attrs map[string]string
}

// IsZero reports whether the skin changes nothing from the stock look.
func (s *Skin) IsZero() bool {
	return s == nil || (s.lookIsZero() && len(s.Scripts) == 0)
}

// lookIsZero reports whether there is nothing for window.__SKIN__ to carry.
func (s *Skin) lookIsZero() bool {
	return s == nil || (s.Title == "" && s.Logo == "" && s.Favicon == "" && len(s.Light) == 0 && len(s.Dark) == 0 && s.Theme == "" && s.Font == "" && s.FontURL == "")
}

// skinMarker is where index.html wants the skin script: early in <head>, so
// the pre-paint theme script that follows can read window.__SKIN__.
const skinMarker = "<!--skin-->"

// injectSkin returns index.html with the skin inlined as window.__SKIN__, or
// unchanged when the skin is empty. json.Marshal escapes <, > and & so the
// payload can never close the <script> element early.
func injectSkin(html []byte, skin *Skin) []byte {
	if skin.IsZero() {
		return html
	}
	if !skin.lookIsZero() {
		html = injectLook(html, skin)
	}
	if tags := scriptTags(skin.Scripts); len(tags) > 0 {
		if i := bytes.Index(html, []byte("</head>")); i >= 0 {
			html = append(append(append([]byte{}, html[:i]...), tags...), html[i:]...)
		}
	}
	return html
}

// scriptTags renders the skin's extra scripts. Every value is HTML-escaped
// and attributes are written in name order so the page is stable.
func scriptTags(scripts []Script) []byte {
	var b bytes.Buffer
	for _, s := range scripts {
		if s.Src == "" {
			continue
		}
		b.WriteString(`<script defer src="` + html.EscapeString(s.Src) + `"`)
		names := make([]string, 0, len(s.Attrs))
		for n := range s.Attrs {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			b.WriteString(" " + html.EscapeString(n) + `="` + html.EscapeString(s.Attrs[n]) + `"`)
		}
		b.WriteString("></script>\n")
	}
	return b.Bytes()
}

func injectLook(html []byte, skin *Skin) []byte {
	js, err := json.Marshal(skin)
	if err != nil {
		return html
	}
	tag := []byte("<script>window.__SKIN__=" + string(js) + "</script>")
	if bytes.Contains(html, []byte(skinMarker)) {
		return bytes.Replace(html, []byte(skinMarker), tag, 1)
	}
	// Older builds without the marker: right after <head> still runs before
	// the theme script.
	if i := bytes.Index(html, []byte("<head>")); i >= 0 {
		i += len("<head>")
		return append(append(append([]byte{}, html[:i]...), tag...), html[i:]...)
	}
	return html
}

// Handler serves the embedded SPA: real files (JS/CSS/images) are served from
// the build, and any other navigable path falls back to index.html so client-
// side routing and deep links work. When no build is embedded it serves a
// placeholder explaining how to build the UI.
//
// skinFor picks the skin for a request (nil, or returning nil, means the
// stock look); it exists so one instance can wear a different skin per
// hostname. The injected page is cached per distinct *Skin, so callers should
// hand back the same pointer for the same skin rather than rebuilding it.
func Handler(skinFor func(*http.Request) *Skin) http.Handler {
	fileServer := http.FileServer(http.FS(ui))
	var pages sync.Map // *Skin -> []byte
	pageFor := func(r *http.Request) []byte {
		var skin *Skin
		if skinFor != nil {
			skin = skinFor(r)
		}
		if skin.IsZero() {
			return indexHTML
		}
		if p, ok := pages.Load(skin); ok {
			return p.([]byte)
		}
		p, _ := pages.LoadOrStore(skin, injectSkin(indexHTML, skin))
		return p.([]byte)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := cleanPath(r.URL.Path)

		// Serve a concrete asset straight from the embedded build.
		if p != "" && isFile(p) {
			if strings.HasPrefix(p, "assets/") {
				// Vite fingerprints asset filenames, so they're immutable.
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			}
			fileServer.ServeHTTP(w, r)
			return
		}

		page := pageFor(r)
		if len(page) == 0 {
			servePlaceholder(w)
			return
		}

		// SPA fallback: hand the route to the client-side router.
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write(page)
	})
}

// IsUIRequest reports whether the web UI should handle this request. It is used
// as a gorilla/mux MatcherFunc registered before the Git controller: it claims
// the home page, embedded assets, and browser navigations, while letting every
// git protocol request fall through to the Git handlers untouched.
func IsUIRequest(r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	if looksLikeGit(r) {
		return false
	}
	p := cleanPath(r.URL.Path)
	if p == "" || isFile(p) {
		// The home page and real assets are always ours.
		return true
	}
	// Otherwise only claim browser navigations, so non-browser clients hitting
	// an unknown path still get a clean 404 from the git/go-get fallthrough.
	return acceptsHTML(r)
}

// looksLikeGit reports whether a request carries git smart/dumb HTTP, LFS, or
// go-get markers. These are stable parts of the git HTTP protocol.
func looksLikeGit(r *http.Request) bool {
	q := r.URL.Query()
	if q.Get("go-get") != "" || q.Get("service") != "" {
		return true
	}
	p := r.URL.Path
	switch {
	case strings.HasSuffix(p, "/info/refs"),
		strings.HasSuffix(p, "/git-upload-pack"),
		strings.HasSuffix(p, "/git-receive-pack"),
		strings.HasSuffix(p, "/git-upload-archive"),
		strings.HasSuffix(p, "/HEAD"),
		strings.Contains(p, "/objects/"),
		strings.Contains(p, "/info/lfs"):
		return true
	}
	return false
}

func acceptsHTML(r *http.Request) bool {
	return strings.Contains(r.Header.Get("Accept"), "text/html")
}

// isFile reports whether p names a regular file in the embedded build.
func isFile(p string) bool {
	f, err := ui.Open(p)
	if err != nil {
		return false
	}
	defer f.Close() //nolint: errcheck
	st, err := f.Stat()
	return err == nil && !st.IsDir()
}

// cleanPath normalizes a URL path to an FS path ("" for root), guarding against
// path traversal.
func cleanPath(p string) string {
	return strings.TrimPrefix(path.Clean("/"+p), "/")
}

const placeholderHTML = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Soft Serve with Sprinkles</title>
<style>
  body { margin:0; min-height:100vh; display:grid; place-items:center;
    font-family: ui-sans-serif, system-ui, sans-serif; background:#fff8ee; color:#3f3f46; }
  .card { text-align:center; padding:2rem; }
  code { background:#1f2937; color:#f3f4f6; padding:.2rem .5rem; border-radius:.4rem; font-size:.9rem; }
  h1 { font-size:1.5rem; margin:.5rem 0; }
  p { color:#71717a; }
</style>
</head>
<body>
  <div class="card">
    <div style="font-size:3rem">🍦</div>
    <h1>Soft Serve <span style="color:#e0457b">with Sprinkles</span></h1>
    <p>The web UI hasn't been built yet.</p>
    <p>Run <code>make web</code> (or <code>pnpm --dir web build</code>) and rebuild the binary.</p>
  </div>
</body>
</html>
`

func servePlaceholder(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write([]byte(placeholderHTML))
}
