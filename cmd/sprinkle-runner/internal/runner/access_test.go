package runner

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"ssws.dev/soft/pkg/cigrant"
)

const accessSecret = "shared-with-the-forge"

// fakeForge answers the one question the runner asks: can anyone read this
// repository? It fails the test if the runner ever sends it credentials.
type fakeForge struct {
	t      *testing.T
	mu     sync.Mutex
	public map[string]bool
	asked  map[string]int
	srv    *httptest.Server
}

func newFakeForge(t *testing.T, public ...string) *fakeForge {
	f := &fakeForge{t: t, public: map[string]bool{}, asked: map[string]int{}}
	for _, p := range public {
		f.public[p] = true
	}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			t.Errorf("the runner sent credentials to the forge: %v", r.Header)
		}
		repo := strings.TrimPrefix(r.URL.Path, "/api/v1/repos/")
		f.mu.Lock()
		f.asked[repo]++
		ok := f.public[repo]
		f.mu.Unlock()
		if !ok {
			http.Error(w, `{"error":"repository not found"}`, http.StatusNotFound)
			return
		}
		io.WriteString(w, `{"name":"`+repo+`"}`) //nolint:errcheck
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeForge) set(repo string, public bool) {
	f.mu.Lock()
	f.public[repo] = public
	f.mu.Unlock()
}

func (f *fakeForge) askedFor(repo string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.asked[repo]
}

// accessFixture is a runner holding finished runs of:
//
//	team/secret  private on the forge, with an artifact
//	team/other   private on the forge
//	team/open    readable by anyone
//
// served with access checks on.
type accessFixture struct {
	t       *testing.T
	runner  *Runner
	forge   *fakeForge
	access  *Access
	handler http.Handler
	now     time.Time
	runs    map[string]string // repo -> run ID
}

func newAccessFixture(t *testing.T) *accessFixture {
	t.Helper()
	exec := &uploadingExecutor{files: map[string]string{"1/out/out.zip": "artifact-bytes"}}
	r := New(Config{Workdir: t.TempDir(), Artifacts: true}, exec, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	f := &accessFixture{t: t, runner: r, now: time.Now(), runs: map[string]string{}}
	for _, repo := range []string{"team/secret", "team/other", "team/open"} {
		f.runs[repo] = f.run(repo)
	}
	f.forge = newFakeForge(t, "team/open")
	f.access = &Access{Secret: accessSecret, ForgeURL: f.forge.srv.URL, Now: func() time.Time { return f.now }}
	f.handler = (&Server{Runner: r, Access: f.access}).Handler()
	return f
}

// run executes one job for repo and returns its run ID.
func (f *accessFixture) run(repo string) string {
	f.t.Helper()
	before := map[string]bool{}
	for _, run := range f.runner.ListRuns(0) {
		before[run.ID] = true
	}
	f.runner.runOne(context.Background(), Job{Repo: repo, Ref: "refs/heads/main", SHA: testSHA})
	for _, run := range f.runner.ListRuns(0) {
		if !before[run.ID] {
			if run.Repo != repo {
				f.t.Fatalf("new run is for %q, want %q", run.Repo, repo)
			}
			return run.ID
		}
	}
	f.t.Fatalf("no run recorded for %s", repo)
	return ""
}

func (f *accessFixture) grant(repo string, ttl time.Duration) string {
	return cigrant.Mint(accessSecret, repo, f.now.Add(ttl))
}

// visitor is what a request brings along besides its path.
type visitor struct {
	grant   string         // ?grant=
	cookies []*http.Cookie // as set by an earlier visit
}

func (f *accessFixture) get(v visitor, path string) *httptest.ResponseRecorder {
	if v.grant != "" {
		sep := "?"
		if strings.Contains(path, "?") {
			sep = "&"
		}
		path += sep + cigrant.Param + "=" + v.grant
	}
	req := httptest.NewRequest(http.MethodGet, path, nil)
	for _, c := range v.cookies {
		req.AddCookie(c)
	}
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, req)
	return w
}

// observed is everything a visitor can tell two answers apart by.
func observed(w *httptest.ResponseRecorder) string {
	var hs []string
	for k, vs := range w.Header() {
		if k != "Date" {
			hs = append(hs, k+": "+strings.Join(vs, ", "))
		}
	}
	sort.Strings(hs)
	return w.Result().Status + "\n" + strings.Join(hs, "\n") + "\n\n" + w.Body.String()
}

// routes are the GET routes that expose a run, with %s for the run ID.
var runRoutes = []string{
	"/runs/%s",
	"/runs/%s?raw=1",
	"/runs/%s?partial=1",
	"/runs/%s/artifacts",
	"/runs/%s/artifacts/out.zip",
}

func routePath(route, runID string) string { return strings.Replace(route, "%s", runID, 1) }

// A visitor who may not read a repository gets, for its runs, logs and
// artifacts, exactly the answer a run that does not exist gets; and the run
// list does not mention it.
func TestHiddenRunsLookLikeMissingRuns(t *testing.T) {
	f := newAccessFixture(t)
	secret := f.runs["team/secret"]
	missing := []string{
		"team__secret/20200101-000000-01234567-9999", // no such run of a real repo
		"team__absent/20200101-000000-01234567-0001", // no such repo
	}
	forged := strings.Replace(f.grant("team/secret", time.Hour), ".", ".0", 1)

	visitors := map[string]visitor{
		"anonymous":               {},
		"expired grant":           {grant: f.grant("team/secret", -time.Second)},
		"forged grant":            {grant: forged},
		"grant under another key": {grant: cigrant.Mint("guessed", "team/secret", f.now.Add(time.Hour))},
		"grant for another repo":  {grant: f.grant("team/other", time.Hour)},
		"grant for the open repo": {grant: f.grant("team/open", time.Hour)},
		"another repo's cookie":   {cookies: []*http.Cookie{{Name: cookieName("team/secret"), Value: f.grant("team/other", time.Hour)}}},
		"expired cookie":          {cookies: []*http.Cookie{{Name: cookieName("team/secret"), Value: f.grant("team/secret", -time.Second)}}},
		"garbage cookie":          {cookies: []*http.Cookie{{Name: cookieName("team/secret"), Value: "1"}}},
	}
	for name, v := range visitors {
		for _, route := range runRoutes {
			got := f.get(v, routePath(route, secret))
			if got.Code != http.StatusNotFound {
				t.Errorf("%s, %s: got %d for the hidden run", name, route, got.Code)
				continue
			}
			if len(got.Result().Cookies()) != 0 {
				t.Errorf("%s, %s: a refused visitor was given a cookie", name, route)
			}
			for _, m := range missing {
				if want := f.get(v, routePath(route, m)); observed(got) != observed(want) {
					t.Errorf("%s, %s: hidden run and missing run %s answer differently:\n--- hidden\n%s\n--- missing\n%s",
						name, route, m, observed(got), observed(want))
				}
			}
		}
		list := f.get(v, "/runs")
		if list.Code != http.StatusOK {
			t.Errorf("%s: run list answered %d", name, list.Code)
		}
		if body := list.Body.String(); strings.Contains(body, "team/secret") || strings.Contains(body, "team__secret") {
			t.Errorf("%s: the run list names the hidden repository", name)
		}
		if !strings.Contains(list.Body.String(), "team/open") {
			t.Errorf("%s: the run list lost the open repository", name)
		}
	}
}

// A grant from the forge opens its repository's runs, and only those. The
// page visit swaps the grant for a cookie and a clean address.
func TestGrantOpensItsRepositorysRuns(t *testing.T) {
	f := newAccessFixture(t)
	secret, other := f.runs["team/secret"], f.runs["team/other"]
	g := visitor{grant: f.grant("team/secret", time.Hour)}

	first := f.get(g, "/runs/"+secret)
	if first.Code != http.StatusSeeOther {
		t.Fatalf("page with a grant: got %d, want a redirect", first.Code)
	}
	if loc := first.Header().Get("Location"); loc != "/runs/"+secret {
		t.Fatalf("redirected to %q, want the address without the grant", loc)
	}
	if first.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Errorf("a response to a grant-bearing address may leak it by Referer")
	}
	cookies := first.Result().Cookies()
	if len(cookies) != 1 || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteLaxMode || cookies[0].Path != "/runs" {
		t.Fatalf("cookie = %+v", cookies)
	}
	if cookies[0].Expires.Unix() != f.now.Add(time.Hour).Unix() {
		t.Errorf("cookie outlives or undercuts the grant: %s", cookies[0].Expires)
	}
	withCookie := visitor{cookies: cookies}

	for _, route := range runRoutes {
		for name, v := range map[string]visitor{"cookie": withCookie, "grant in the address": g} {
			path := routePath(route, secret)
			w := f.get(v, path)
			if route == "/runs/%s" && v.grant != "" {
				continue // the redirect, checked above
			}
			if w.Code != http.StatusOK {
				t.Errorf("%s, %s: got %d", name, route, w.Code)
			}
			// The same visitor gets nothing for another private repository.
			if w := f.get(v, routePath(route, other)); w.Code != http.StatusNotFound {
				t.Errorf("%s, %s: a grant for team/secret opened team/other (%d)", name, route, w.Code)
			}
		}
	}
	if body := f.get(withCookie, "/runs/"+secret+"/artifacts/out.zip").Body.String(); body != "artifact-bytes" {
		t.Errorf("artifact = %q", body)
	}
	if body := f.get(withCookie, "/runs/"+secret+"/artifacts").Body.String(); body != `{"artifacts":[{"name":"out.zip","size":14}]}`+"\n" {
		t.Errorf("artifact list = %q", body)
	}
	list := f.get(withCookie, "/runs").Body.String()
	if !strings.Contains(list, "team/secret") || strings.Contains(list, "team/other") {
		t.Errorf("run list with a team/secret cookie shows the wrong repositories")
	}

	// When the grant expires, so does the access it bought.
	f.now = f.now.Add(time.Hour + time.Second)
	for _, v := range []visitor{withCookie, g} {
		if w := f.get(v, "/runs/"+secret+"?raw=1"); w.Code != http.StatusNotFound {
			t.Errorf("an expired grant still opens the run (%d)", w.Code)
		}
	}
}

// Runs of a repository anyone can read on the forge need no grant, the
// forge is not asked on every request, and the answer is not kept forever.
func TestOpenRepositorysRunsNeedNoGrant(t *testing.T) {
	f := newAccessFixture(t)
	open := f.runs["team/open"]
	for i := 0; i < 3; i++ {
		for _, route := range runRoutes {
			if w := f.get(visitor{}, routePath(route, open)); w.Code != http.StatusOK {
				t.Fatalf("%s: got %d", route, w.Code)
			}
		}
	}
	if n := f.forge.askedFor("team/open"); n != 1 {
		t.Errorf("forge asked %d times about one repository within a minute", n)
	}

	// Made private on the forge: hidden once the remembered answer lapses.
	f.forge.set("team/open", false)
	f.now = f.now.Add(publicTTL + time.Second)
	if w := f.get(visitor{}, "/runs/"+open+"?raw=1"); w.Code != http.StatusNotFound {
		t.Errorf("runs still open after the repository went private (%d)", w.Code)
	}
	if strings.Contains(f.get(visitor{}, "/runs").Body.String(), "team/open") {
		t.Errorf("run list still shows the repository after it went private")
	}
}

// A run in flight and a run from before job.json existed are gated like any
// other; a run dir with no record of its repository is shown to nobody.
func TestRunsAreGatedWhateverTheirRecord(t *testing.T) {
	f := newAccessFixture(t)
	runDir := func(id string) string {
		return filepath.Join(f.runner.cfg.Workdir, "runs", filepath.FromSlash(id))
	}

	// In flight: job.json and a log, no result yet.
	inFlight := f.run("team/secret")
	if err := os.Remove(filepath.Join(runDir(inFlight), "result.json")); err != nil {
		t.Fatal(err)
	}
	// Old: result.json only.
	old := f.run("team/secret")
	if err := os.Remove(filepath.Join(runDir(old), "job.json")); err != nil {
		t.Fatal(err)
	}
	// Unrecorded: a log and nothing else.
	bare := f.run("team/open")
	for _, name := range []string{"job.json", "result.json"} {
		if err := os.Remove(filepath.Join(runDir(bare), name)); err != nil {
			t.Fatal(err)
		}
	}

	g := visitor{grant: f.grant("team/secret", time.Hour)}
	for name, id := range map[string]string{"in flight": inFlight, "old": old} {
		if w := f.get(visitor{}, "/runs/"+id+"?raw=1"); w.Code != http.StatusNotFound {
			t.Errorf("%s run is open to an anonymous visitor (%d)", name, w.Code)
		}
		if w := f.get(g, "/runs/"+id+"?raw=1"); w.Code != http.StatusOK {
			t.Errorf("%s run is closed to a visitor with a grant (%d)", name, w.Code)
		}
	}
	for _, v := range []visitor{{}, g, {grant: f.grant("team/open", time.Hour)}} {
		if w := f.get(v, "/runs/"+bare+"?raw=1"); w.Code != http.StatusNotFound {
			t.Errorf("a run with no recorded repository was served (%d)", w.Code)
		}
	}
}

// a/b and a__b share a run directory. Access follows the repository each
// run recorded, never the directory name.
func TestRunDirectoryNameDoesNotDecideAccess(t *testing.T) {
	f := newAccessFixture(t)
	slash, under := f.run("a/b"), f.run("a__b")
	if filepath.Dir(slash) != filepath.Dir(under) {
		t.Fatalf("expected one directory, got %s and %s", slash, under)
	}
	for _, c := range []struct {
		grantFor, run string
		want          int
	}{
		{"a/b", slash, http.StatusOK},
		{"a/b", under, http.StatusNotFound},
		{"a__b", under, http.StatusOK},
		{"a__b", slash, http.StatusNotFound},
	} {
		v := visitor{grant: f.grant(c.grantFor, time.Hour)}
		if w := f.get(v, "/runs/"+c.run+"?raw=1"); w.Code != c.want {
			t.Errorf("grant for %s on run %s: got %d, want %d", c.grantFor, c.run, w.Code, c.want)
		}
	}

	// A record that disagrees with its directory is not believed.
	dir := filepath.Join(f.runner.cfg.Workdir, "runs", filepath.FromSlash(slash))
	for _, name := range []string{"job.json", "result.json"} {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		edited := strings.Replace(string(data), `"a/b"`, `"team/open"`, 1)
		if err := os.WriteFile(filepath.Join(dir, name), []byte(edited), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if w := f.get(visitor{}, "/runs/"+slash+"?raw=1"); w.Code != http.StatusNotFound {
		t.Errorf("a run dir claiming to be another repository's was served (%d)", w.Code)
	}
}

// The settings at the edges: everything open on request, nothing shown
// without a forge to ask, and nothing shown when access is not configured.
func TestAccessModes(t *testing.T) {
	f := newAccessFixture(t)
	secret, open := f.runs["team/secret"], f.runs["team/open"]
	serve := func(a *Access, path string) int {
		w := httptest.NewRecorder()
		(&Server{Runner: f.runner, Access: a}).Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		return w.Code
	}
	for name, c := range map[string]struct {
		access       *Access
		secret, open int
	}{
		"runs-public":  {&Access{Public: true}, http.StatusOK, http.StatusOK},
		"no forge url": {&Access{Secret: accessSecret}, http.StatusNotFound, http.StatusNotFound},
		"unconfigured": {nil, http.StatusNotFound, http.StatusNotFound},
		"zero value":   {&Access{}, http.StatusNotFound, http.StatusNotFound},
		"forge is down": {&Access{Secret: accessSecret, ForgeURL: "http://127.0.0.1:1"},
			http.StatusNotFound, http.StatusNotFound},
	} {
		if got := serve(c.access, "/runs/"+secret+"?raw=1"); got != c.secret {
			t.Errorf("%s: private repo's run got %d, want %d", name, got, c.secret)
		}
		if got := serve(c.access, "/runs/"+open+"?raw=1"); got != c.open {
			t.Errorf("%s: open repo's run got %d, want %d", name, got, c.open)
		}
		if got := serve(c.access, "/runs"); got != http.StatusOK {
			t.Errorf("%s: run list got %d", name, got)
		}
	}

	// Without a secret, grants do not verify but open repositories still show.
	noSecret := &Access{ForgeURL: f.forge.srv.URL}
	if got := serve(noSecret, "/runs/"+open+"?raw=1"); got != http.StatusOK {
		t.Errorf("no secret: open repo's run got %d", got)
	}
	if got := serve(noSecret, "/runs/"+secret+"?raw=1&grant="+cigrant.Mint("", "team/secret", time.Now().Add(time.Hour))); got != http.StatusNotFound {
		t.Errorf("no secret: private repo's run got %d", got)
	}
}
