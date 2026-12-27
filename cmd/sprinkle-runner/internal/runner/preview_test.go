package runner

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"ssws.dev/soft/pkg/cigrant"
)

func zipOf(t *testing.T, files map[string]string) string {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.WriteString(w, content)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

type previewFixture struct {
	t       *testing.T
	runner  *Runner
	handler http.Handler
	now     time.Time
	run     string // a run with a preview
	bare    string // a run without one
}

func newPreviewFixture(t *testing.T, site map[string]string) *previewFixture {
	t.Helper()
	exec := &uploadingExecutor{files: map[string]string{
		"1/preview/preview.zip": zipOf(t, site),
		"1/other/other.zip":     zipOf(t, map[string]string{"index.html": "not the preview"}),
	}}
	r := New(Config{Workdir: t.TempDir(), Artifacts: true}, exec, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	f := &previewFixture{t: t, runner: r, now: time.Now()}
	one := func() string {
		before := len(r.ListRuns(0))
		r.runOne(context.Background(), Job{Repo: "team/site", Ref: "refs/heads/wip/kkmpptxzrspx", SHA: testSHA, Source: SourceJJ})
		runs := r.ListRuns(0)
		if len(runs) != before+1 {
			t.Fatalf("no run recorded")
		}
		return runs[0].ID
	}
	f.run = one()
	exec.files = map[string]string{"1/other/other.zip": "x"}
	f.bare = one()
	if f.run == f.bare {
		t.Fatal("two runs share an ID")
	}
	access := &Access{Secret: accessSecret, Now: func() time.Time { return f.now }}
	f.handler = (&Server{Runner: r, Access: access}).Handler()
	return f
}

func (f *previewFixture) grant(run string, ttl time.Duration) string {
	return cigrant.Mint(accessSecret, cigrant.PreviewScope(run), f.now.Add(ttl))
}

func (f *previewFixture) get(path string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
	return w
}

var testSite = map[string]string{
	"index.html":      `<link rel="stylesheet" href="css/site.css"><a href="blog/">blog</a>`,
	"css/site.css":    "body{color:teal}",
	"js/app.mjs":      "export const x = 1",
	"blog/index.html": "<h1>blog</h1>",
	"404.html":        "<h1>this site's own not found</h1>",
	"data.bin":        "\x00\x01",
}

func TestPreviewServesTheSite(t *testing.T) {
	f := newPreviewFixture(t, testSite)
	if !f.runner.HasPreview(f.run) || f.runner.HasPreview(f.bare) {
		t.Fatalf("HasPreview: with %v, without %v", f.runner.HasPreview(f.run), f.runner.HasPreview(f.bare))
	}
	base := "/preview/" + f.run + "/" + f.grant(f.run, time.Hour)
	for path, want := range map[string]struct {
		code        int
		ctype, body string
	}{
		"/":                 {200, "text/html", `href="css/site.css"`},
		"/index.html":       {200, "text/html", `href="blog/"`},
		"/css/site.css":     {200, "text/css", "color:teal"},
		"/js/app.mjs":       {200, "javascript", "export const"},
		"/blog/":            {200, "text/html", "<h1>blog</h1>"},
		"/data.bin":         {200, "application/octet-stream", "\x00\x01"},
		"/nope.html":        {404, "text/html", "own not found"},
		"/blog/missing.css": {404, "text/html", "own not found"},
	} {
		w := f.get(base + path)
		if w.Code != want.code || !strings.Contains(w.Header().Get("Content-Type"), want.ctype) || !strings.Contains(w.Body.String(), want.body) {
			t.Errorf("%s: %d %q %q", path, w.Code, w.Header().Get("Content-Type"), w.Body.String())
		}
		// The pages are rendered, so every one is sandboxed into an origin
		// of its own and its files can be fetched from there.
		csp := w.Header().Get("Content-Security-Policy")
		if !strings.HasPrefix(csp, "sandbox") || strings.Contains(csp, "allow-same-origin") {
			t.Errorf("%s: Content-Security-Policy %q", path, csp)
		}
		if w.Header().Get("Access-Control-Allow-Origin") != "*" || w.Header().Get("Referrer-Policy") != "no-referrer" ||
			w.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("%s: headers %v", path, w.Header())
		}
		if len(w.Result().Cookies()) != 0 {
			t.Errorf("%s: a preview set a cookie", path)
		}
	}
	// Relative links only work below a directory address.
	for path, want := range map[string]string{"": base + "/", "/blog": base + "/blog/"} {
		w := f.get(base + path)
		if w.Code != http.StatusMovedPermanently || w.Header().Get("Location") != want {
			t.Errorf("%q: %d to %q, want a redirect to %q", path, w.Code, w.Header().Get("Location"), want)
		}
	}
}

func TestPreviewWithoutItsOwnNotFoundPage(t *testing.T) {
	f := newPreviewFixture(t, map[string]string{"index.html": "home"})
	base := "/preview/" + f.run + "/" + f.grant(f.run, time.Hour)
	if w := f.get(base + "/nope"); w.Code != http.StatusNotFound || strings.Contains(w.Body.String(), "home") {
		t.Errorf("%d %q", w.Code, w.Body.String())
	}
}

// Every way of not being let in looks like a run that is not there.
func TestPreviewNeedsItsOwnGrant(t *testing.T) {
	f := newPreviewFixture(t, testSite)
	good := f.grant(f.run, time.Hour)
	if w := f.get("/preview/" + f.run + "/" + good + "/"); w.Code != http.StatusOK {
		t.Fatalf("the right grant: %d", w.Code)
	}
	missing := f.get("/preview/team__site/20200101-000000-00000000-0001/" + good + "/")
	if missing.Code != http.StatusNotFound {
		t.Fatalf("a run that is not there: %d", missing.Code)
	}
	wipGrant := cigrant.Mint(accessSecret, cigrant.WipScope("team/site"), f.now.Add(time.Hour))
	for name, path := range map[string]string{
		"no grant":                         "/preview/" + f.run + "/x/",
		"a grant for another run":          "/preview/" + f.run + "/" + f.grant(f.bare, time.Hour) + "/",
		"a grant that has run out":         "/preview/" + f.run + "/" + f.grant(f.run, -time.Second) + "/",
		"a reader's grant":                 "/preview/" + f.run + "/" + cigrant.Mint(accessSecret, "team/site", f.now.Add(time.Hour)) + "/",
		"a work-in-progress grant":         "/preview/" + f.run + "/" + wipGrant + "/",
		"another secret":                   "/preview/" + f.run + "/" + cigrant.Mint("other", cigrant.PreviewScope(f.run), f.now.Add(time.Hour)) + "/",
		"a run without a preview":          "/preview/" + f.bare + "/" + f.grant(f.bare, time.Hour) + "/",
		"the grant in the query":           "/preview/" + f.run + "/x/?grant=" + good,
		"a path out of the archive":        "/preview/" + f.run + "/" + good + "/..%2f..%2fresult.json",
		"another artifact of the same run": "/preview/" + f.run + "/" + good + "/other.zip",
	} {
		w := f.get(path)
		if w.Code != http.StatusNotFound {
			t.Errorf("%s: %d %q", name, w.Code, w.Body.String())
		}
		if name != "a path out of the archive" && name != "another artifact of the same run" && w.Body.String() != missing.Body.String() {
			t.Errorf("%s is told apart from a run that is not there: %q", name, w.Body.String())
		}
	}
	// A preview grant opens the preview and nothing else of the run.
	for _, path := range []string{"/runs/" + f.run + "?raw=1", "/runs/" + f.run + "/artifacts", "/runs/" + f.run + "/artifacts/preview.zip", "/runs"} {
		w := f.get(path + map[bool]string{true: "&", false: "?"}[strings.Contains(path, "?")] + "grant=" + good)
		if path == "/runs" {
			if strings.Contains(w.Body.String(), "kkmpptxzrspx") {
				t.Error("a preview grant lists the run")
			}
			continue
		}
		if w.Code != http.StatusNotFound {
			t.Errorf("a preview grant opened %s (%d)", path, w.Code)
		}
	}
	// Later, the same address is closed.
	f.now = f.now.Add(2 * time.Hour)
	if w := f.get("/preview/" + f.run + "/" + good + "/"); w.Code != http.StatusNotFound {
		t.Errorf("after the grant ran out: %d", w.Code)
	}
}

func TestPreviewRefusesAHugeFile(t *testing.T) {
	f := newPreviewFixture(t, map[string]string{"index.html": "home", "big.bin": strings.Repeat("a", previewFileLimit+1)})
	base := "/preview/" + f.run + "/" + f.grant(f.run, time.Hour)
	if w := f.get(base + "/big.bin"); w.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("big file: %d", w.Code)
	}
	if w := f.get(base + "/"); w.Code != http.StatusOK {
		t.Errorf("the rest of the site: %d", w.Code)
	}
}

func TestReportNamesThePreviewOfAChangeInProgress(t *testing.T) {
	var mu sync.Mutex
	var got []map[string]string
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := map[string]string{}
		_ = json.NewDecoder(r.Body).Decode(&p)
		mu.Lock()
		got = append(got, p)
		mu.Unlock()
		w.WriteHeader(http.StatusCreated)
	}))
	defer stub.Close()
	rep := &StatusReporter{APIURL: stub.URL, Token: "t", PublicURL: "https://ci.example/",
		HasPreview: func(run string) bool { return run == "team__site/with" }}
	wip := Job{Repo: "team/site", Ref: "refs/heads/wip/x", SHA: testSHA, Source: SourceJJ}
	rep.Report(context.Background(), wip, "team__site/with", "pending", "running")
	rep.Report(context.Background(), wip, "team__site/with", "failure", "failed")
	rep.Report(context.Background(), wip, "team__site/without", "success", "passed")
	rep.Report(context.Background(), Job{Repo: "team/site", Ref: "refs/heads/main", SHA: testSHA}, "team__site/with", "success", "passed")
	(&StatusReporter{APIURL: stub.URL, Token: "t", HasPreview: rep.HasPreview}).Report(context.Background(), wip, "team__site/with", "success", "passed")
	mu.Lock()
	defer mu.Unlock()
	want := []string{"", "https://ci.example/preview/team__site/with", "", "", ""}
	if len(got) != len(want) {
		t.Fatalf("%d reports", len(got))
	}
	for i, w := range want {
		if got[i]["preview_url"] != w {
			t.Errorf("report %d: preview_url %q, want %q", i, got[i]["preview_url"], w)
		}
	}
}
