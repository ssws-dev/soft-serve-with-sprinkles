package companion

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"

	"ssws.dev/soft/cmd/sprinkle-jj/internal/jjtest"
)

const (
	appRepo = "team/app"

	aliceToken = "tok-alice" // may push to team/app
	bobToken   = "tok-bob"   // may push to team/app
	carolToken = "tok-carol" // has an account, may only read
	svcToken   = "tok-svc"   // the service's own: may only read
	upToken    = "up-secret" // jj-server's static token

	changeA = "kkmpptxzrspxrzommnulwmwkkqwworpl"
	changeB = "zzzzyyyyxxxxwwwwvvvvuuuuttttssss"
	changeC = "llllmmmmnnnnooooppppqqqqrrrrssss"
)

// world is a forge with one repository and three users, a fake jj-server,
// and the companion between them, served over HTTP.
type world struct {
	t     *testing.T
	forge *jjtest.Forge
	// work is where the test makes commits. It is also the store behind
	// the fake jj-server, so a commit made here is one jj-server has.
	work  *jjtest.Repo
	jj    *jjtest.Server
	state string
	svc   *Service
	srv   *httptest.Server
	base  string // the forge's main when the world starts

	mu        sync.Mutex
	views     map[string]jjtest.View       // jj repository -> what it shows
	imported  map[string]map[string]string // jj repository -> forge branches at its last import
	imports   []string                     // jj repositories imported into, in order
	importErr error
}

func newWorld(t *testing.T) *world {
	t.Helper()
	w := &world{t: t, forge: jjtest.NewForge(t), work: jjtest.NewRepo(t), state: t.TempDir(),
		views: map[string]jjtest.View{}, imported: map[string]map[string]string{}}
	w.forge.AddUser("alice", aliceToken)
	w.forge.AddUser("bob", bobToken)
	w.forge.AddUser("carol", carolToken)
	w.forge.AddUser("svc", svcToken)
	w.forge.AddRepo(appRepo, "alice", "bob")
	w.forge.AddRepo("team/other", "bob")
	w.work.Write("README.md", "hello\n")
	w.base = w.work.Commit("first")
	w.pushPast("main", w.base)
	w.jj = jjtest.StartServer(t, w.work.GitDir())
	w.start()
	return w
}

// start starts the companion on the world's state directory. Calling it
// again is a restart: what was on disk is kept, what was in memory is gone.
func (w *world) start() {
	w.t.Helper()
	if w.srv != nil {
		w.srv.Close()
	}
	svc, err := New(Config{Forge: w.forge.URL, ForgeToken: svcToken, Upstream: w.jj.URL, UpstreamToken: upToken,
		StateDir: w.state, PublicURL: "https://jj.example"})
	if err != nil {
		w.t.Fatal(err)
	}
	svc.importer = w.importer
	w.svc = svc
	w.srv = httptest.NewServer(svc.Handler())
	w.t.Cleanup(w.srv.Close)
}

// importer stands in for `jj server import-git`: each forge branch that
// moved since this jj repository's last import moves its bookmark.
func (w *world) importer(repo, _, jjRepo string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.imports = append(w.imports, jjRepo)
	if w.importErr != nil {
		return w.importErr
	}
	v := w.views[jjRepo]
	marks := map[string][]string{}
	for name, targets := range v.Bookmarks {
		marks[name] = targets
	}
	now := w.svc.branches(repo)
	for name, id := range now {
		if w.imported[jjRepo][name] != id {
			marks[name] = []string{id}
		}
	}
	v.Bookmarks = marks
	w.imported[jjRepo] = now
	w.views[jjRepo] = v
	w.jj.SetView(jjRepo, v)
	return nil
}

func (w *world) importsInto(jjRepo string) (n int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, r := range w.imports {
		if r == jjRepo {
			n++
		}
	}
	return n
}

// show makes a jj repository show v, as its user's next jj command would.
func (w *world) show(jjRepo string, v jjtest.View) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.views[jjRepo] = v
	w.jj.SetView(jjRepo, v)
}

// bookmarks is what a jj repository's bookmarks are now.
func (w *world) bookmarks(jjRepo string) map[string][]string {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := map[string][]string{}
	for name, targets := range w.views[jjRepo].Bookmarks {
		out[name] = targets
	}
	return out
}

// pushPast moves a branch on the forge the way another Git client would,
// without going through the companion.
func (w *world) pushPast(branch, commit string) {
	w.t.Helper()
	w.work.Run(nil, "push", "-q", "--force", w.forge.Dir(appRepo), commit+":refs/heads/"+branch)
}

// forgetAnswers drops what the companion remembers of the forge's answers,
// as the passing of half a minute does.
func (w *world) forgetAnswers() {
	w.svc.cacheMu.Lock()
	w.svc.cache = map[string]cached{}
	w.svc.cacheMu.Unlock()
}

type answer struct {
	Code int
	Body map[string]any
	Raw  string
}

func (w *world) call(method, token, path string) answer {
	w.t.Helper()
	req, err := http.NewRequest(method, w.srv.URL+path, nil)
	if err != nil {
		w.t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "token "+token)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		w.t.Fatal(err)
	}
	defer res.Body.Close() //nolint:errcheck
	raw, _ := io.ReadAll(res.Body)
	a := answer{Code: res.StatusCode, Raw: strings.TrimSpace(string(raw))}
	_ = json.Unmarshal(raw, &a.Body)
	return a
}

type provisioned struct{ Project, Repo string }

// provision gets a user their jj repository for team/app.
func (w *world) provision(token string) provisioned {
	w.t.Helper()
	a := w.call(http.MethodPost, token, "/jj/v1/repos/"+appRepo)
	if a.Code != http.StatusOK {
		w.t.Fatalf("provision: %d %s", a.Code, a.Raw)
	}
	return provisioned{a.Body["project_id"].(string), a.Body["repo_id"].(string)}
}

// conn is a gRPC connection to the companion, as a jj client makes.
func (w *world) conn() *grpc.ClientConn {
	w.t.Helper()
	c, err := grpc.NewClient(strings.TrimPrefix(w.srv.URL, "http://"), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		w.t.Fatal(err)
	}
	w.t.Cleanup(func() { c.Close() }) //nolint:errcheck
	return c
}

// as is a context carrying a token the way the jj client sends it.
func as(token string) context.Context {
	if token == "" {
		return context.Background()
	}
	return metadata.AppendToOutgoingContext(context.Background(), "authorization", "Bearer "+token)
}

var errImport = errors.New("the importer failed")
