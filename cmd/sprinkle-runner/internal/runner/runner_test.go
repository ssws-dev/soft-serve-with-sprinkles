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

func (f *fakeExecutor) Execute(_ context.Context, job Job, logw io.Writer) (int, error) {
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
		if err := r.Enqueue(Job{Repo: "a/b", Ref: "refs/heads/main", SHA: sha}); err != nil {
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
	return &Server{Runner: r, TriggerSecret: triggerSecret, WebhookSecret: webhookSecret}, fake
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
