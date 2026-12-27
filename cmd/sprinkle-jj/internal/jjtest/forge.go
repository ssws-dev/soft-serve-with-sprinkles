package jjtest

import (
	"encoding/json"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// Forge is a fake forge: it knows users by their tokens, which of them may
// push to which repository, and it serves the repositories' Git over HTTP
// with git's own http-backend. It answers the three questions the companion
// asks a forge the way Soft Serve with Sprinkles does.
type Forge struct {
	t    testing.TB
	URL  string
	root string
	git  string // git http-backend

	mu      sync.Mutex
	users   map[string]string          // token -> user
	writers map[string]map[string]bool // repo -> users who may push
	pushes  []Push
	refused []Push
}

// Push is one push the forge received.
type Push struct{ User, Repo string }

// NewForge starts a forge. It skips the test where git has no http-backend.
func NewForge(t testing.TB) *Forge {
	t.Helper()
	execPath, err := exec.Command("git", "--exec-path").Output()
	if err != nil {
		t.Skipf("git is not usable here: %v", err)
	}
	backend := filepath.Join(strings.TrimSpace(string(execPath)), "git-http-backend")
	if _, err := os.Stat(backend); err != nil {
		t.Skipf("git has no http-backend here: %v", err)
	}
	f := &Forge{t: t, root: t.TempDir(), git: backend, users: map[string]string{}, writers: map[string]map[string]bool{}}
	srv := httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(srv.Close)
	f.URL = srv.URL
	return f
}

// AddUser gives a user a token.
func (f *Forge) AddUser(user, token string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.users[token] = user
}

// AddRepo creates an empty repository and says who may push to it. Everyone
// with a token may read it.
func (f *Forge) AddRepo(repo string, writers ...string) {
	f.t.Helper()
	if out, err := exec.Command("git", "init", "-q", "--bare", "-b", "main", f.Dir(repo)).CombinedOutput(); err != nil {
		f.t.Fatalf("git init: %v: %s", err, out)
	}
	f.SetWriters(repo, writers...)
}

// SetWriters replaces who may push to a repository.
func (f *Forge) SetWriters(repo string, writers ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.writers[repo] = map[string]bool{}
	for _, w := range writers {
		f.writers[repo][w] = true
	}
}

// Dir is where a repository is on disk, for pushing to it past the forge.
func (f *Forge) Dir(repo string) string { return filepath.Join(f.root, repo+".git") }

// Git runs git on a repository's directory and returns what it printed.
func (f *Forge) Git(repo string, args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"--git-dir", f.Dir(repo)}, args...)...)
	cmd.Env = gitEnv()
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// Branch returns the commit a branch is at, or "" if there is no such branch.
func (f *Forge) Branch(repo, name string) string {
	out, err := f.Git(repo, "rev-parse", "-q", "--verify", "refs/heads/"+name)
	if err != nil {
		return ""
	}
	return out
}

// RefusedPushes lists the pushes git clients tried and the forge refused.
func (f *Forge) RefusedPushes() []Push {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Push(nil), f.refused...)
}

// Pushes lists the pushes received so far.
func (f *Forge) Pushes() []Push {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Push(nil), f.pushes...)
}

func (f *Forge) exists(repo string) bool {
	_, err := os.Stat(f.Dir(repo))
	return err == nil
}

func (f *Forge) serve(w http.ResponseWriter, r *http.Request) {
	auth := r.Header.Get("Authorization")
	token, isToken := strings.CutPrefix(auth, "token ")
	f.mu.Lock()
	user := f.users[token]
	f.mu.Unlock()
	if !isToken {
		user = "" // the forge's Git routes refuse "Bearer"
	}
	switch {
	case r.URL.Path == "/api/v1/user":
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"authenticated": user != "", "username": user})
	case strings.HasPrefix(r.URL.Path, "/api/v1/repos/"):
		repo := strings.TrimPrefix(r.URL.Path, "/api/v1/repos/")
		if user == "" || !f.exists(repo) {
			http.Error(w, `{"error":"not found"}`, http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"name": repo})
	default:
		repo, _, ok := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), ".git/")
		if !ok || !f.exists(repo) {
			http.NotFound(w, r)
			return
		}
		if user == "" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		push := r.URL.Query().Get("service") == "git-receive-pack" || strings.HasSuffix(r.URL.Path, "/git-receive-pack")
		f.mu.Lock()
		may := f.writers[repo][user]
		if push && may && r.Method == http.MethodPost {
			f.pushes = append(f.pushes, Push{user, repo})
		}
		if push && !may && strings.HasPrefix(r.UserAgent(), "git/") {
			f.refused = append(f.refused, Push{user, repo})
		}
		f.mu.Unlock()
		if push && !may {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		(&cgi.Handler{Path: f.git, Env: []string{
			"GIT_PROJECT_ROOT=" + f.root, "GIT_HTTP_EXPORT_ALL=1", "REMOTE_USER=" + user,
			"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
		}}).ServeHTTP(w, r)
	}
}
