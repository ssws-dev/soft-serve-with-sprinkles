package runner

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const testSHA = "53762335d45dea4b20d31cd43bce19ecd3a22dd1"

// fakeExecutor lets tests observe concurrency and dictate outcomes.
type fakeExecutor struct {
	mu         sync.Mutex
	running    int32
	maxRunning int32
	gate       chan struct{} // when non-nil, Execute blocks until it closes
	exitCode   int
	err        error
	executed   []Job
}

func (f *fakeExecutor) Execute(_ context.Context, job Job, env RunEnv, logw io.Writer) (int, error) {
	cur := atomic.AddInt32(&f.running, 1)
	for {
		max := atomic.LoadInt32(&f.maxRunning)
		if cur <= max || atomic.CompareAndSwapInt32(&f.maxRunning, max, cur) {
			break
		}
	}
	if f.gate != nil {
		<-f.gate
	}
	fmt.Fprintf(logw, "fake run of %s@%s\n", job.Repo, job.SHA[:8])
	f.mu.Lock()
	f.executed = append(f.executed, job)
	f.mu.Unlock()
	atomic.AddInt32(&f.running, -1)
	return f.exitCode, f.err
}

func TestEventPayload(t *testing.T) {
	for _, ref := range []string{"refs/heads/main", "refs/tags/v1.2.3"} {
		payload, err := Job{Repo: "owner/repo", Ref: ref, SHA: testSHA}.EventPayload()
		if err != nil {
			t.Fatal(err)
		}
		var got struct {
			Ref        string `json:"ref"`
			After      string `json:"after"`
			Act        bool   `json:"act"`
			Repository struct {
				FullName string `json:"full_name"`
			} `json:"repository"`
		}
		if err := json.Unmarshal(payload, &got); err != nil {
			t.Fatal(err)
		}
		if got.Ref != ref || got.After != testSHA || got.Repository.FullName != "owner/repo" {
			t.Errorf("payload mismatch for %s: %+v", ref, got)
		}
		// Workflows gate GitHub-only jobs on `!github.event.act`; without this
		// marker those jobs run under act and fail on things act cannot do.
		if !got.Act {
			t.Errorf("payload for %s is missing the act marker", ref)
		}
	}
}

func TestJobValidate(t *testing.T) {
	valid := Job{Repo: "owner/repo", Ref: "refs/heads/main", SHA: testSHA}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid job rejected: %v", err)
	}
	cases := map[string]Job{
		"traversal repo": {Repo: "../etc", Ref: "refs/heads/main", SHA: testSHA},
		"absolute repo":  {Repo: "/etc/passwd", Ref: "refs/heads/main", SHA: testSHA},
		"dotdot inside":  {Repo: "a/../b", Ref: "refs/heads/main", SHA: testSHA},
		"short sha":      {Repo: "a/b", Ref: "refs/heads/main", SHA: "abc123"},
		"zero sha":       {Repo: "a/b", Ref: "refs/heads/main", SHA: strings.Repeat("0", 40)},
		"bare ref":       {Repo: "a/b", Ref: "main", SHA: testSHA},
	}
	for name, job := range cases {
		if err := job.Validate(); err == nil {
			t.Errorf("%s: expected rejection, got nil", name)
		}
	}
}

func newTestRunner(t *testing.T, cfg Config, exec Executor) *Runner {
	t.Helper()
	if cfg.Workdir == "" {
		cfg.Workdir = t.TempDir()
	}
	r := New(cfg, exec, nil, nil)
	r.Start(context.Background())
	t.Cleanup(r.Close)
	return r
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestConcurrencyRespected(t *testing.T) {
	fake := &fakeExecutor{gate: make(chan struct{})}
	r := newTestRunner(t, Config{Concurrency: 2, QueueSize: 16}, fake)

	for i := 0; i < 5; i++ {
		sha := fmt.Sprintf("%040x", i+1)
		repo := fmt.Sprintf("a/r%d", i) // distinct repos: one repo never runs twice at once
		if err := r.Enqueue(Job{Repo: repo, Ref: "refs/heads/main", SHA: sha}); err != nil {
			t.Fatal(err)
		}
	}
	waitFor(t, "both workers busy", func() bool { return atomic.LoadInt32(&fake.running) == 2 })
	close(fake.gate)
	waitFor(t, "all jobs executed", func() bool {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		return len(fake.executed) == 5
	})
	if max := atomic.LoadInt32(&fake.maxRunning); max != 2 {
		t.Errorf("max concurrent runs = %d, want 2", max)
	}
}

// A burst for one repo runs one at a time, and doesn't hold the
// other workers hostage: a second repo queued behind the burst still runs.
func TestOneRepoRunsSerially(t *testing.T) {
	fake := &fakeExecutor{gate: make(chan struct{})}
	r := newTestRunner(t, Config{Concurrency: 3, QueueSize: 16}, fake)

	for i := 0; i < 4; i++ {
		sha := fmt.Sprintf("%040x", i+1)
		if err := r.Enqueue(Job{Repo: "a/burst", Ref: "refs/heads/main", SHA: sha}); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.Enqueue(Job{Repo: "a/other", Ref: "refs/heads/main", SHA: fmt.Sprintf("%040x", 99)}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "burst and other both running", func() bool { return atomic.LoadInt32(&fake.running) == 2 })
	close(fake.gate)
	waitFor(t, "all jobs executed", func() bool {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		return len(fake.executed) == 5
	})
	if max := atomic.LoadInt32(&fake.maxRunning); max != 2 {
		t.Errorf("max concurrent runs = %d, want 2 (one per repo)", max)
	}
	// Order within a burst is not asserted: two workers drawing jobs for the
	// same busy repo park them in whichever order they win the lock.
}

func TestQueueFull(t *testing.T) {
	fake := &fakeExecutor{gate: make(chan struct{})}
	defer close(fake.gate)
	r := newTestRunner(t, Config{Concurrency: 1, QueueSize: 1}, fake)

	// First job occupies the worker, second fills the queue.
	if err := r.Enqueue(Job{Repo: "a/b", Ref: "refs/heads/main", SHA: testSHA}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "worker busy", func() bool { return atomic.LoadInt32(&fake.running) == 1 })
	if err := r.Enqueue(Job{Repo: "a/b", Ref: "refs/heads/main", SHA: testSHA}); err != nil {
		t.Fatal(err)
	}
	if err := r.Enqueue(Job{Repo: "a/b", Ref: "refs/heads/main", SHA: testSHA}); err != ErrQueueFull {
		t.Fatalf("expected ErrQueueFull, got %v", err)
	}
}

func TestRunPersistenceAndPrune(t *testing.T) {
	workdir := t.TempDir()
	fake := &fakeExecutor{exitCode: 1} // failing workflow
	r := newTestRunner(t, Config{Concurrency: 1, KeepRuns: 2, Workdir: workdir}, fake)

	for i := 0; i < 4; i++ {
		sha := fmt.Sprintf("%040x", i+1)
		if err := r.Enqueue(Job{Repo: "owner/repo", Ref: "refs/heads/main", SHA: sha}); err != nil {
			t.Fatal(err)
		}
	}
	repoRuns := filepath.Join(workdir, "runs", "owner__repo")
	waitFor(t, "all runs finished and pruned", func() bool {
		entries, err := os.ReadDir(repoRuns)
		if err != nil {
			return false
		}
		fake.mu.Lock()
		done := len(fake.executed) == 4
		fake.mu.Unlock()
		return done && len(entries) == 2
	})

	entries, err := os.ReadDir(repoRuns)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		data, err := os.ReadFile(filepath.Join(repoRuns, e.Name(), "result.json"))
		if err != nil {
			t.Fatalf("result.json missing in %s: %v", e.Name(), err)
		}
		var res Result
		if err := json.Unmarshal(data, &res); err != nil {
			t.Fatal(err)
		}
		if res.State != "failure" || res.ExitCode != 1 {
			t.Errorf("run %s: state=%s exit=%d, want failure/1", e.Name(), res.State, res.ExitCode)
		}
		if _, err := os.Stat(filepath.Join(repoRuns, e.Name(), "log.txt")); err != nil {
			t.Errorf("log.txt missing in %s", e.Name())
		}
	}
}

func newTestServer(t *testing.T, triggerSecret, webhookSecret string, allowlist []string) (*Server, *fakeExecutor) {
	t.Helper()
	fake := &fakeExecutor{}
	r := newTestRunner(t, Config{Concurrency: 1, QueueSize: 16, Allowlist: allowlist}, fake)
	return &Server{Runner: r, TriggerSecret: triggerSecret, WebhookSecret: webhookSecret, Access: &Access{Public: true}}, fake
}

func postTrigger(srv *Server, secret string, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/trigger", strings.NewReader(body))
	if secret != "" {
		req.Header.Set(TriggerSecretHeader, secret)
	}
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	return w
}

func TestTriggerAuth(t *testing.T) {
	srv, fake := newTestServer(t, "sesame", "", nil)
	body := fmt.Sprintf(`{"repo":"a/b","ref":"refs/heads/main","sha":"%s"}`, testSHA)

	if w := postTrigger(srv, "", body); w.Code != http.StatusUnauthorized {
		t.Errorf("missing secret: got %d, want 401", w.Code)
	}
	if w := postTrigger(srv, "wrong", body); w.Code != http.StatusUnauthorized {
		t.Errorf("bad secret: got %d, want 401", w.Code)
	}
	fake.mu.Lock()
	ran := len(fake.executed)
	fake.mu.Unlock()
	if ran != 0 {
		t.Fatalf("unauthorized trigger caused %d run(s)", ran)
	}

	if w := postTrigger(srv, "sesame", body); w.Code != http.StatusAccepted {
		t.Errorf("good secret: got %d, want 202: %s", w.Code, w.Body)
	}
	waitFor(t, "job executed", func() bool {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		return len(fake.executed) == 1
	})
}

func TestTriggerValidationAndAllowlist(t *testing.T) {
	srv, _ := newTestServer(t, "sesame", "", []string{"allowed/repo"})

	bad := fmt.Sprintf(`{"repo":"../evil","ref":"refs/heads/main","sha":"%s"}`, testSHA)
	if w := postTrigger(srv, "sesame", bad); w.Code != http.StatusBadRequest {
		t.Errorf("traversal repo: got %d, want 400", w.Code)
	}
	denied := fmt.Sprintf(`{"repo":"other/repo","ref":"refs/heads/main","sha":"%s"}`, testSHA)
	if w := postTrigger(srv, "sesame", denied); w.Code != http.StatusForbidden {
		t.Errorf("non-allowlisted: got %d, want 403", w.Code)
	}
	ok := fmt.Sprintf(`{"repo":"allowed/repo","ref":"refs/heads/main","sha":"%s"}`, testSHA)
	if w := postTrigger(srv, "sesame", ok); w.Code != http.StatusAccepted {
		t.Errorf("allowlisted: got %d, want 202", w.Code)
	}
}

func TestTriggerUnconfigured(t *testing.T) {
	srv, _ := newTestServer(t, "", "whsec", nil)
	body := fmt.Sprintf(`{"repo":"a/b","ref":"refs/heads/main","sha":"%s"}`, testSHA)
	if w := postTrigger(srv, "anything", body); w.Code != http.StatusForbidden {
		t.Errorf("unconfigured trigger: got %d, want 403", w.Code)
	}
}

func signWebhook(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func postWebhook(srv *Server, event, sig string, body []byte) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/webhook", bytes.NewReader(body))
	req.Header.Set("X-SoftServe-Event", event)
	if sig != "" {
		req.Header.Set("X-SoftServe-Signature", sig)
	}
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	return w
}

func TestWebhookHMAC(t *testing.T) {
	srv, fake := newTestServer(t, "", "whsec", nil)
	// Raw-body HMAC: trailing newline must be part of the signed bytes.
	body := []byte(fmt.Sprintf(
		`{"ref":"refs/heads/main","after":"%s","repository":{"name":"a/b"}}`+"\n", testSHA))

	if w := postWebhook(srv, "push", "", body); w.Code != http.StatusUnauthorized {
		t.Errorf("missing signature: got %d, want 401", w.Code)
	}
	if w := postWebhook(srv, "push", signWebhook("wrong-secret", body), body); w.Code != http.StatusUnauthorized {
		t.Errorf("bad signature: got %d, want 401", w.Code)
	}
	if w := postWebhook(srv, "push", signWebhook("whsec", body[:len(body)-1]), body); w.Code != http.StatusUnauthorized {
		t.Errorf("signature over altered bytes: got %d, want 401", w.Code)
	}
	fake.mu.Lock()
	ran := len(fake.executed)
	fake.mu.Unlock()
	if ran != 0 {
		t.Fatalf("unauthorized webhook caused %d run(s)", ran)
	}

	if w := postWebhook(srv, "push", signWebhook("whsec", body), body); w.Code != http.StatusAccepted {
		t.Errorf("valid signature: got %d, want 202: %s", w.Code, w.Body)
	}
	waitFor(t, "webhook job executed", func() bool {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		return len(fake.executed) == 1
	})
}

func TestWebhookIgnoresNonPushAndDeletions(t *testing.T) {
	srv, fake := newTestServer(t, "", "whsec", nil)

	body := []byte(`{"anything":"here"}`)
	if w := postWebhook(srv, "repository", signWebhook("whsec", body), body); w.Code != http.StatusOK {
		t.Errorf("non-push event: got %d, want 200", w.Code)
	}
	del := []byte(fmt.Sprintf(
		`{"ref":"refs/heads/gone","after":"%s","repository":{"name":"a/b"}}`, strings.Repeat("0", 40)))
	if w := postWebhook(srv, "push", signWebhook("whsec", del), del); w.Code != http.StatusOK {
		t.Errorf("ref deletion: got %d, want 200", w.Code)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if len(fake.executed) != 0 {
		t.Errorf("ignored deliveries caused %d run(s)", len(fake.executed))
	}
}

type statusPost struct {
	Path  string
	Auth  string
	State string `json:"state"`
	Ctx   string `json:"context"`
	Desc  string `json:"description"`
	URL   string `json:"target_url"`
}

func TestStatusReporterSequence(t *testing.T) {
	var mu sync.Mutex
	var posts []statusPost
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var p statusPost
		if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
			t.Errorf("bad status body: %v", err)
		}
		p.Path = r.URL.Path
		p.Auth = r.Header.Get("Authorization")
		mu.Lock()
		posts = append(posts, p)
		mu.Unlock()
		w.WriteHeader(http.StatusCreated)
	}))
	defer stub.Close()

	fake := &fakeExecutor{}
	workdir := t.TempDir()
	r := New(Config{Concurrency: 1, Workdir: workdir}, fake,
		&StatusReporter{APIURL: stub.URL, Token: "ss_tok", PublicURL: "http://runner:8977"}, nil)
	r.Start(context.Background())
	defer r.Close()

	if err := r.Enqueue(Job{Repo: "owner/repo", Ref: "refs/heads/main", SHA: testSHA}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "both statuses posted", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(posts) == 2
	})

	mu.Lock()
	defer mu.Unlock()
	wantPath := "/api/v1/repos/owner/repo/statuses/" + testSHA
	for i, want := range []string{"pending", "success"} {
		p := posts[i]
		if p.State != want || p.Path != wantPath || p.Auth != "token ss_tok" || p.Ctx != StatusContext {
			t.Errorf("post %d = %+v, want state %s at %s", i, p, want, wantPath)
		}
		if !strings.HasPrefix(p.URL, "http://runner:8977/runs/owner__repo/") {
			t.Errorf("post %d target_url = %q", i, p.URL)
		}
	}
	// target_url must resolve to this run's log through the runner itself
	if _, ok := r.LogPath(strings.TrimPrefix(posts[1].URL, "http://runner:8977/runs/")); !ok {
		t.Errorf("target_url %q does not resolve to a log", posts[1].URL)
	}
}

func TestStatusReporterFailureIsNonFatal(t *testing.T) {
	fake := &fakeExecutor{}
	workdir := t.TempDir()
	// Point at a port nothing listens on: reports fail, runs must not.
	r := New(Config{Concurrency: 1, Workdir: workdir}, fake,
		&StatusReporter{APIURL: "http://127.0.0.1:1", Token: "t"}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	r.Start(context.Background())
	defer r.Close()

	if err := r.Enqueue(Job{Repo: "a/b", Ref: "refs/heads/main", SHA: testSHA}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "run completed despite report failures", func() bool {
		runs := r.ListRuns(1)
		return len(runs) == 1 && runs[0].State == "success"
	})
}

func TestRunLogPages(t *testing.T) {
	srv, _ := newTestServer(t, "sesame", "", nil)

	body := fmt.Sprintf(`{"repo":"owner/repo","ref":"refs/heads/main","sha":"%s"}`, testSHA)
	if w := postTrigger(srv, "sesame", body); w.Code != http.StatusAccepted {
		t.Fatalf("trigger: %d", w.Code)
	}
	waitFor(t, "run listed", func() bool { return len(srv.Runner.ListRuns(10)) == 1 })

	get := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		return w
	}

	list := get("/runs")
	if list.Code != http.StatusOK ||
		!strings.Contains(list.Body.String(), "owner/repo") ||
		!strings.Contains(list.Body.String(), testSHA[:8]) {
		t.Errorf("/runs = %d: %.200s", list.Code, list.Body)
	}

	runID := srv.Runner.ListRuns(1)[0].ID
	logPage := get("/runs/" + runID)
	if logPage.Code != http.StatusOK || !strings.Contains(logPage.Body.String(), "fake run of owner/repo") {
		t.Errorf("/runs/%s = %d: %.200s", runID, logPage.Code, logPage.Body)
	}
	// The default view is now the themed HTML page with a state badge.
	if ct := logPage.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("log page content-type = %q, want text/html", ct)
	}
	if !strings.Contains(logPage.Body.String(), "badge b-success") {
		t.Errorf("log page missing success badge: %.300s", logPage.Body)
	}

	// ?raw=1 still streams the untouched plain log for tooling / copy.
	rawPage := get("/runs/" + runID + "?raw=1")
	if ct := rawPage.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
		t.Errorf("raw content-type = %q, want text/plain", ct)
	}
	if !strings.Contains(rawPage.Body.String(), "fake run of owner/repo") {
		t.Errorf("raw log missing content: %.200s", rawPage.Body)
	}

	if w := get("/runs/owner__repo/nope"); w.Code != http.StatusNotFound {
		t.Errorf("missing run: got %d, want 404", w.Code)
	}
	if _, ok := srv.Runner.LogPath("../../etc/passwd"); ok {
		t.Error("traversal runID resolved")
	}
	if _, ok := srv.Runner.LogPath("../.."); ok {
		t.Error("dotdot runID resolved")
	}
}

func TestActExecutorCloneURL(t *testing.T) {
	e := &ActExecutor{CloneURL: "http://localhost:23232/{repo}.git", CloneToken: "ss_secret"}
	got, err := e.cloneURL("owner/repo")
	if err != nil {
		t.Fatal(err)
	}
	if want := "http://ss_secret@localhost:23232/owner/repo.git"; got != want {
		t.Errorf("cloneURL = %q, want %q", got, want)
	}

	e.CloneToken = ""
	got, err = e.cloneURL("owner/repo")
	if err != nil {
		t.Fatal(err)
	}
	if want := "http://localhost:23232/owner/repo.git"; got != want {
		t.Errorf("cloneURL without token = %q, want %q", got, want)
	}

	e.CloneURL = "http://localhost:23232/repo.git" // no placeholder
	if _, err := e.cloneURL("owner/repo"); err == nil {
		t.Error("expected error for template without {repo}")
	}
}
