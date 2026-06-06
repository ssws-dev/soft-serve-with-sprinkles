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
	Handler().ServeHTTP(rec, req(http.MethodGet, "/", "text/html"))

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
