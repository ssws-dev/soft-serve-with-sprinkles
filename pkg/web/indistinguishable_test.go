package web

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/keygen"
	"github.com/charmbracelet/soft-serve/pkg/backend"
	"github.com/charmbracelet/soft-serve/pkg/config"
	"github.com/charmbracelet/soft-serve/pkg/proto"
	"github.com/charmbracelet/soft-serve/pkg/utils"
	"github.com/gorilla/mux"
	"pgregory.net/rapid"
)

// The rule these tests hold every HTTP surface to:
//
//	A caller who may not read a repository gets the same answer as for a
//	repository that does not exist.
//
// "May not read" has two causes here: the repository is private (upstream's
// rule), or the request arrived on a white-labeled host whose prefix does not
// cover it (the tenant rule, which applies to every caller, the owner
// included). The routes are read off the routers, so a route added later is
// covered without touching this file.

const (
	hiddenName = "team/secret" // exists, but the caller may not read it
	absentName = "team/absent" // does not exist
)

type sameAnswerFixture struct {
	ctx     context.Context
	be      *backend.Backend
	handler http.Handler
	// callers maps a label to an Authorization header value ("" = anonymous).
	callers map[string]func(repo string) string
}

// newSameAnswerFixture builds a full router over a real backend holding:
//
//	team/secret   private, owned by "owner", with a release asset on disk
//	other/public  public, owned by "owner", outside the tenant's prefix
//	team          public, owned by "owner", also outside it
//
// and a tenant on host tenant.test that owns the "team/" prefix.
func newSameAnswerFixture(t *testing.T) *sameAnswerFixture {
	t.Helper()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	ctx, be, _ := newLFSTestContext(t)
	cfg := config.FromContext(ctx)
	cfg.SSH.KeyPath = filepath.Join(cfg.DataPath, "ssh", "host_key")
	_, err := keygen.New(cfg.SSH.KeyPath, keygen.WithKeyType(keygen.Ed25519), keygen.WithWrite())
	must(err)
	cfg.Tenants = []config.TenantConfig{{Hosts: []string{"tenant.test"}, Prefix: "team/"}}

	owner, err := be.CreateUser(ctx, "owner", proto.UserOptions{})
	must(err)
	stranger, err := be.CreateUser(ctx, "stranger", proto.UserOptions{})
	must(err)
	_, err = be.CreateRepository(ctx, hiddenName, owner, proto.RepositoryOptions{Private: true})
	must(err)
	_, err = be.CreateRepository(ctx, "other/public", owner, proto.RepositoryOptions{})
	must(err)
	// A public repository named like the tenant's prefix without its slash:
	// "team" is not inside "team/".
	_, err = be.CreateRepository(ctx, "team", owner, proto.RepositoryOptions{})
	must(err)

	// Something for an ungated handler to leak: an asset under each name.
	for _, name := range []string{hiddenName, "other/public"} {
		dir := assetDir(cfg.DataPath, name, "v1")
		must(os.MkdirAll(dir, 0o755))
		must(os.WriteFile(filepath.Join(dir, "a.bin"), []byte("asset"), 0o644))
	}

	strangerToken, err := be.CreateAccessToken(ctx, stranger, "t", time.Now().Add(time.Hour))
	must(err)
	ownerToken, err := be.CreateAccessToken(ctx, owner, "t", time.Now().Add(time.Hour))
	must(err)

	return &sameAnswerFixture{
		ctx: ctx, be: be, handler: NewRouter(ctx),
		callers: map[string]func(string) string{
			"anonymous":       func(string) string { return "" },
			"stranger-token":  func(string) string { return "Token " + strangerToken },
			"bad-token":       func(string) string { return "Token ss_0000000000000000000000000000000000000000" },
			"stranger-basic":  func(string) string { return "Basic " + basic("stranger", strangerToken) },
			"stranger-bearer": func(repo string) string { return "Bearer " + mintJWT(ctx, t, stranger, repo) },
			"owner-token":     func(string) string { return "Token " + ownerToken },
		},
	}
}

// request describes one probe: everything about it except the repository.
type probe struct {
	method string
	// path has one %s where the repository name goes.
	path   string
	host   string
	caller string
	body   string
}

// reply is everything a caller observes, minus what legitimately differs
// between two requests (the date, and the repository name the caller typed
// being echoed back).
type reply struct {
	code    int
	headers string
	body    string
}

func (f *sameAnswerFixture) ask(p probe, repo string) reply {
	target := fmt.Sprintf(p.path, repo)
	var body *strings.Reader
	if p.body != "" {
		body = strings.NewReader(p.body)
	} else {
		body = strings.NewReader("")
	}
	req := httptest.NewRequestWithContext(context.Background(), p.method, target, body)
	if p.host != "" {
		req.Host = p.host
	}
	if auth := f.callers[p.caller](repo); auth != "" {
		req.Header.Set("Authorization", auth)
	}
	if strings.Contains(target, "/info/lfs/") {
		req.Header.Set("Accept", "application/vnd.git-lfs+json")
		req.Header.Set("Content-Type", "application/vnd.git-lfs+json")
	}
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, req)

	scrub := func(s string) string { return strings.ReplaceAll(s, repo, "<repo>") }
	var hs []string
	for k, vs := range w.Header() {
		if k == "Date" {
			continue
		}
		hs = append(hs, k+": "+scrub(strings.Join(vs, ", ")))
	}
	sort.Strings(hs)
	return reply{code: w.Code, headers: strings.Join(hs, "\n"), body: scrub(w.Body.String())}
}

// fataler is the part of testing.TB that both *testing.T and *rapid.T have.
type fataler interface {
	Helper()
	Fatalf(format string, args ...any)
}

// same fails the test when the hidden and the absent repository are told
// apart, and returns the shared status code.
func (f *sameAnswerFixture) same(t fataler, p probe, hidden, absent string) int {
	t.Helper()
	got, want := f.ask(p, hidden), f.ask(p, absent)
	if got != want {
		t.Fatalf("%s %s host=%q caller=%s tells %q from %q:\n  %s: %d %q\n      %s\n  %s: %d %q\n      %s",
			p.method, p.path, p.host, p.caller, hidden, absent,
			hidden, got.code, got.body, strings.ReplaceAll(got.headers, "\n", "; "),
			absent, want.code, want.body, strings.ReplaceAll(want.headers, "\n", "; "))
	}
	return got.code
}

var routeVarRe = regexp.MustCompile(`\{([A-Za-z_]+)(?::[^{}]*(?:\{[^{}]*\}[^{}]*)*)?\}`)

// sampleFor gives a value matching each route variable used in the tree.
var sampleFor = map[string]string{
	"id":      "0123abc",
	"sha":     strings.Repeat("a", 40),
	"tag":     "v1",
	"name":    "a.bin",
	"rev":     strings.Repeat("b", 40),
	"slug":    "epic-1",
	"oid":     strings.Repeat("c", 64),
	"lock_id": "1",
}

// apiRepoRoutes walks the API router and returns method + path (with %s for
// the repository) for every route that names a repository.
func apiRepoRoutes(t *testing.T) [][2]string {
	t.Helper()
	r := mux.NewRouter()
	APIController(context.Background(), r)
	var out [][2]string
	err := r.Walk(func(route *mux.Route, _ *mux.Router, _ []*mux.Route) error {
		tpl, err := route.GetPathTemplate()
		if err != nil || !strings.Contains(tpl, "{repo") {
			return nil
		}
		methods, _ := route.GetMethods()
		if len(methods) == 0 {
			methods = []string{http.MethodGet}
		}
		path := routeVarRe.ReplaceAllStringFunc(tpl, func(m string) string {
			name := routeVarRe.FindStringSubmatch(m)[1]
			if name == "repo" {
				return "%s"
			}
			v, ok := sampleFor[name]
			if !ok {
				t.Fatalf("route %s: no sample value for {%s}; add one to sampleFor", tpl, name)
			}
			return v
		})
		for _, m := range methods {
			out = append(out, [2]string{m, path})
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(out) < 20 {
		t.Fatalf("walked only %d API repo routes; the walk is broken", len(out))
	}
	return out
}

// gitRepoRoutes returns a probe path for every git, LFS and go-get route.
func gitRepoRoutes() [][2]string {
	out := [][2]string{
		{http.MethodGet, "/%s?go-get=1"},
		{http.MethodGet, "/%s/sub/pkg?go-get=1"},
		{http.MethodGet, "/%s.git/info/refs?service=git-upload-pack"},
		{http.MethodGet, "/%s.git/info/refs?service=git-upload-archive"},
		{http.MethodGet, "/%s.git/info/refs"},
		{http.MethodPost, "/%s.git/git-upload-pack"},
		{http.MethodPost, "/%s.git/git-upload-archive"},
		{http.MethodGet, "/%s.git/HEAD"},
		{http.MethodGet, "/%s.git/objects/info/packs"},
		{http.MethodGet, "/%s.git/objects/info/alternates"},
		{http.MethodGet, "/%s.git/objects/aa/" + strings.Repeat("a", 38)},
		{http.MethodGet, "/%s.git/objects/pack/pack-" + strings.Repeat("a", 40) + ".pack"},
		{http.MethodGet, "/%s.git/objects/pack/pack-" + strings.Repeat("a", 40) + ".idx"},
		{http.MethodPost, "/%s.git/info/lfs/objects/batch"},
		{http.MethodGet, "/%s.git/info/lfs/objects/basic/" + strings.Repeat("c", 64)},
		{http.MethodPut, "/%s.git/info/lfs/objects/basic/" + strings.Repeat("c", 64)},
		{http.MethodPost, "/%s.git/info/lfs/objects/basic/verify"},
		{http.MethodGet, "/%s.git/info/lfs/locks"},
		{http.MethodPost, "/%s.git/info/lfs/locks"},
		{http.MethodPost, "/%s.git/info/lfs/locks/verify"},
		{http.MethodPost, "/%s.git/info/lfs/locks/1/unlock"},
	}
	return out
}

// pushRoutes may create a missing repository for a signed-in caller, so a
// private and a missing name legitimately differ for callers who may create.
// They must still agree for callers who may not (and for every caller on a
// tenant host that does not own the name).
func pushRoutes() [][2]string {
	return [][2]string{
		{http.MethodGet, "/%s.git/info/refs?service=git-receive-pack"},
		{http.MethodPost, "/%s.git/git-receive-pack"},
	}
}

var lfsBatchBody = `{"operation":"download","objects":[{"oid":"` + strings.Repeat("c", 64) + `","size":1}]}`

// TestPrivateAndMissingRepositoriesLookTheSame probes every repository route
// as every caller who may not read the private repository.
func TestPrivateAndMissingRepositoriesLookTheSame(t *testing.T) {
	f := newSameAnswerFixture(t)
	routes := append(apiRepoRoutes(t), gitRepoRoutes()...)
	callers := []string{"anonymous", "stranger-token", "bad-token", "stranger-basic", "stranger-bearer"}

	for _, rt := range routes {
		for _, caller := range callers {
			p := probe{method: rt[0], path: rt[1], caller: caller}
			if strings.HasSuffix(rt[1], "/batch") {
				p.body = lfsBatchBody
			}
			code := f.same(t, p, hiddenName, absentName)
			if code >= 200 && code < 300 && !strings.Contains(rt[1], "go-get") {
				t.Errorf("%s %s as %s: %d for a repository the caller may not read", rt[0], rt[1], caller, code)
			}
		}
	}
	// Callers who cannot create a repository see no difference on a push.
	for _, rt := range pushRoutes() {
		for _, caller := range []string{"anonymous", "bad-token"} {
			f.same(t, probe{method: rt[0], path: rt[1], caller: caller}, hiddenName, absentName)
		}
	}
	// None of the probes created the absent repository.
	if _, err := f.be.Repository(f.ctx, absentName); err == nil {
		t.Fatalf("probing created %q", absentName)
	}
}

// TestTenantHostHidesRepositoriesOutsideItsPrefix probes every route on a
// white-labeled host for a public repository the tenant does not own. Every
// caller, its owner included, must get the answer a missing repository gets.
func TestTenantHostHidesRepositoriesOutsideItsPrefix(t *testing.T) {
	f := newSameAnswerFixture(t)
	routes := append(append(apiRepoRoutes(t), gitRepoRoutes()...), pushRoutes()...)

	for _, rt := range routes {
		for caller := range f.callers {
			p := probe{method: rt[0], path: rt[1], host: "tenant.test", caller: caller}
			if strings.HasSuffix(rt[1], "/batch") {
				p.body = lfsBatchBody
			}
			code := f.same(t, p, "other/public", "other/absent")
			if code >= 200 && code < 300 {
				t.Errorf("%s %s on the tenant host as %s: %d for a repository outside the prefix", rt[0], rt[1], caller, code)
			}
		}
	}
	if _, err := f.be.Repository(f.ctx, "other/absent"); err == nil {
		t.Fatal("a push through the tenant host created a repository outside its prefix")
	}

	// The same repository is served on the bare host, so the probes above
	// were hiding something real.
	for _, path := range []string{"/api/v1/repos/%s", "/%s?go-get=1", "/api/v1/repos/%s/releases/v1/assets/a.bin"} {
		if got := f.ask(probe{method: http.MethodGet, path: path, caller: "anonymous"}, "other/public"); got.code != http.StatusOK {
			t.Errorf("bare host %s = %d, want 200", path, got.code)
		}
	}
}

// spellings are ways a caller may decorate a repository name in a URL. None
// of them may turn "hidden" into something distinguishable from "absent".
var spellings = []string{
	"%s", "%s.git", "%s.git.git", "%s/", "%s/.", "%s/..", "%s//", "/%s",
	"%s/.git", "%s/..git", "%s/...git", "%s/x/..", "%s%%2e%%2e", "%s%%2f", "%s%%00",
	"./%s", "../%s", "x/../%s", "%s/x/...git", "%s.GIT", "%s/objects",
}

// TestNameSpellingsDoNotRevealRepositories is the property form of the two
// tests above: for any route, caller, host and spelling of the name, a
// repository the caller may not read answers exactly like a missing one.
func TestNameSpellingsDoNotRevealRepositories(t *testing.T) {
	f := newSameAnswerFixture(t)
	routes := append(apiRepoRoutes(t), gitRepoRoutes()...)
	upper := func(s string) string { return strings.ToUpper(s) }

	rapid.Check(t, func(rt *rapid.T) {
		route := rapid.SampledFrom(routes).Draw(rt, "route")
		spelling := rapid.SampledFrom(spellings).Draw(rt, "spelling")
		tenant := rapid.Bool().Draw(rt, "tenant")
		shout := rapid.Bool().Draw(rt, "uppercase")

		p := probe{method: route[0], path: strings.Replace(route[1], "%s", spelling, 1)}
		hidden, absent := hiddenName, absentName
		callers := []string{"anonymous", "stranger-token", "bad-token", "stranger-basic"}
		if tenant {
			p.host = "tenant.test"
			hidden, absent = "other/public", "other/absent"
			callers = append(callers, "owner-token")
		}
		if shout {
			hidden, absent = upper(hidden), upper(absent)
		}
		p.caller = rapid.SampledFrom(callers).Draw(rt, "caller")
		if strings.HasSuffix(route[1], "/batch") {
			p.body = lfsBatchBody
		}
		f.same(rt, p, hidden, absent)
	})
}

// TestTenantNeverServesAnotherPrefix states the tenant rule directly: on a
// tenant host, whatever the caller types, a 2xx answer for a repository
// route means the name is inside the tenant's prefix once canonical.
func TestTenantNeverServesAnotherPrefix(t *testing.T) {
	f := newSameAnswerFixture(t)
	segment := rapid.SampledFrom([]string{
		"team", "other", "public", "secret", "..", ".", "", ".git", "..git", "...git",
		"team.git", "other.git", "TEAM", "x",
	})
	rapid.Check(t, func(rt *rapid.T) {
		name := strings.Join(rapid.SliceOfN(segment, 1, 5).Draw(rt, "segments"), "/")
		path := rapid.SampledFrom([]string{
			"/api/v1/repos/%s", "/api/v1/repos/%s/refs", "/api/v1/repos/%s/releases/v1/assets/a.bin",
			"/%s?go-get=1", "/%s.git/info/refs?service=git-upload-pack", "/%s.git/HEAD",
		}).Draw(rt, "path")
		caller := rapid.SampledFrom([]string{"anonymous", "owner-token"}).Draw(rt, "caller")

		got := f.ask(probe{method: http.MethodGet, path: path, host: "tenant.test", caller: caller}, name)
		if got.code < 200 || got.code >= 300 {
			return
		}
		// A go-get on a tenant host may answer for a name without the
		// prefix ("secret" is team/secret there), or for an enclosing
		// repository. Whatever it answers for, the repository it points Go
		// at must be inside the prefix.
		if strings.Contains(path, "go-get") {
			if !goGetStaysInPrefix(got.body, name) {
				rt.Fatalf("tenant host pointed go-get for %q outside its prefix: %s", name, got.body)
			}
			return
		}
		if !strings.HasPrefix(utils.SanitizeRepo(name), "team/") {
			rt.Fatalf("tenant host served %s for %q: %d %s", path, name, got.code, got.body)
		}
	})
}

// goGetStaysInPrefix reports whether a go-get answer from the tenant host
// points Go at a repository under team/. The fixture replaces the name that
// was asked for with "<repo>" in bodies, so that is put back first.
func goGetStaysInPrefix(body, asked string) bool {
	return strings.Contains(strings.ReplaceAll(body, "<repo>", asked), " git http://tenant.test/team/")
}

// The names a tenant's go-get must and must not answer for, spelled out:
// the property test above only meets them by chance.
func TestTenantGoGetWithAndWithoutThePrefix(t *testing.T) {
	f := newSameAnswerFixture(t)
	for _, tc := range []struct {
		name, caller string
		want         int
		clone        string
	}{
		{"team/secret", "owner-token", 200, "http://tenant.test/team/secret.git"},
		{"secret", "owner-token", 200, "http://tenant.test/team/secret.git"},
		{"secret/cmd/tool", "owner-token", 200, "http://tenant.test/team/secret.git"},
		{"secret", "anonymous", 404, ""},
		{"team/secret", "anonymous", 404, ""},
		{"missing", "owner-token", 404, ""},
		{"other/public", "owner-token", 404, ""},
		{"public", "owner-token", 404, ""},
		{"team", "owner-token", 404, ""},
		{"", "owner-token", 404, ""},
	} {
		got := f.ask(probe{method: http.MethodGet, path: "/%s?go-get=1", host: "tenant.test", caller: tc.caller}, tc.name)
		if got.code != tc.want {
			t.Errorf("%s as %s: got %d, want %d", tc.name, tc.caller, got.code, tc.want)
			continue
		}
		if body := strings.ReplaceAll(got.body, "<repo>", tc.name); tc.clone != "" && !strings.Contains(body, " git "+tc.clone+`"`) {
			t.Errorf("%s as %s: want clone URL %s, got %s", tc.name, tc.caller, tc.clone, body)
		}
	}
}

func basic(user, pass string) string {
	req, _ := http.NewRequest(http.MethodGet, "/", nil) //nolint:noctx
	req.SetBasicAuth(user, pass)
	return strings.TrimPrefix(req.Header.Get("Authorization"), "Basic ")
}
