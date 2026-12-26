package cmd

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"ssws.dev/soft/pkg/backend"
	"ssws.dev/soft/pkg/cigrant"
	"ssws.dev/soft/pkg/config"
	"ssws.dev/soft/pkg/db"
	"ssws.dev/soft/pkg/proto"
	"ssws.dev/soft/pkg/store"
)

// stubRunner stands in for sprinkle-runner's raw-log route. Like the real
// one it answers only a request that carries a valid grant for the run's
// repository, and 404s everything else.
type stubRunner struct {
	*httptest.Server
	mu      sync.Mutex
	logs    map[string]string // "repo/run" -> log
	hits    []string          // paths asked for, in order
	onFetch func()            // called after each served fetch
}

func newStubRunner(t *testing.T) *stubRunner {
	t.Helper()
	s := &stubRunner{logs: map[string]string{}}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.hits = append(s.hits, r.URL.Path)
		s.mu.Unlock()
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "/runs/secret/1?"+r.URL.RawQuery, http.StatusFound)
			return
		}
		parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/runs/"), "/")
		if len(parts) != 2 || r.URL.Query().Get("raw") == "" {
			http.NotFound(w, r)
			return
		}
		if _, ok := cigrant.Verify(testGrantSecret, parts[0], r.URL.Query().Get(cigrant.Param), time.Now()); !ok {
			http.NotFound(w, r)
			return
		}
		s.mu.Lock()
		log, ok := s.logs[parts[0]+"/"+parts[1]]
		s.mu.Unlock()
		if !ok {
			http.NotFound(w, r)
			return
		}
		from := 0
		if rg := r.Header.Get("Range"); rg != "" {
			from, _ = strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(rg, "bytes="), "-"))
			if from >= len(log) {
				w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
				return
			}
			w.WriteHeader(http.StatusPartialContent)
		}
		fmt.Fprint(w, log[from:]) //nolint:errcheck
		if s.onFetch != nil {
			s.onFetch()
		}
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *stubRunner) set(key, log string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.logs[key] = log
}

// logFixture is statusFixture with the main runner's links fetched from a
// stub: the links say testRunner, the forge fetches from the stub.
func logFixture(t *testing.T) (ctx, owner context.Context, shas map[string]string, runner *stubRunner) {
	t.Helper()
	ctx, owner, shas = statusFixture(t)
	runner = newStubRunner(t)
	cfg := config.FromContext(ctx)
	cfg.Statuses.RunnerURL = testRunner + "=" + runner.URL
	return ctx, owner, shas, runner
}

func TestStatusLogPrintsTheRunLogSafely(t *testing.T) {
	_, owner, _, runner := logFixture(t)
	runner.set("secret/1", "step one\n\x1b[32mok\x1b[0m\n\x1b]0;owned\x07\x1b[2Jdone\r\n")

	out, _, err := runRepoOutput(t, owner, "status", "secret", "--log")
	if err != nil {
		t.Fatal(err)
	}
	if want := "step one\n\x1b[32mok\x1b[0m\n]0;owneddone\n"; out != want {
		t.Fatalf("log = %q, want %q", out, want)
	}

	// The public repository's log comes the same way.
	runner.set("open/1", "public log\n")
	out, _, err = runRepoOutput(t, owner, "status", "open", "main", "-l")
	if err != nil || out != "public log\n" {
		t.Fatalf("public log = %q, %v", out, err)
	}
}

func TestStatusLogFollowsARunUntilItFinishes(t *testing.T) {
	ctx, owner, shas, runner := logFixture(t)
	old := followEvery
	followEvery = time.Millisecond
	t.Cleanup(func() { followEvery = old })

	rr, err := backend.FromContext(ctx).Repository(ctx, "secret")
	if err != nil {
		t.Fatal(err)
	}
	setState := func(state string) {
		if err := store.FromContext(ctx).SetCommitStatus(ctx, db.FromContext(ctx), rr.ID(), shas["secret"],
			"sprinkle-runner", state, "", testRunner+"/runs/secret/1", proto.UserFromContext(owner).ID()); err != nil {
			t.Error(err)
		}
	}
	setState("pending")

	// The log grows by a line on each fetch; the run finishes after the
	// third, with one more line written at the same moment.
	lines := []string{"one\n", "two\n", "three\n", "last\n"}
	n := 0
	runner.onFetch = func() {
		runner.mu.Lock()
		defer runner.mu.Unlock()
		if n < 2 {
			n++
			runner.logs["secret/1"] += lines[n]
		} else if n == 2 {
			n++
			runner.logs["secret/1"] += lines[n]
			setState("success")
		}
	}
	runner.set("secret/1", lines[0])

	done := make(chan struct{})
	var out string
	go func() {
		defer close(done)
		out, _, err = runRepoOutput(t, owner, "status", "secret", "--follow")
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("follow did not stop when the run finished")
	}
	if err != nil {
		t.Fatal(err)
	}
	if out != "one\ntwo\nthree\nlast\n" {
		t.Fatalf("followed log = %q", out)
	}

	// Without --follow a pending run's log is printed once.
	setState("pending")
	runner.onFetch = nil
	out, _, err = runRepoOutput(t, owner, "status", "secret", "--log")
	if err != nil || out != "one\ntwo\nthree\nlast\n" {
		t.Fatalf("one-shot log of a pending run = %q, %v", out, err)
	}
}

func TestStatusLogOnlyFetchesFromConfiguredRunners(t *testing.T) {
	ctx, owner, shas, runner := logFixture(t)
	runner.set("secret/1", "the log\n")
	runner.set("secret/2", "fallback log\n")
	be := backend.FromContext(ctx)
	rr, err := be.Repository(ctx, "secret")
	if err != nil {
		t.Fatal(err)
	}

	// The fixture's "elsewhere" status links outside every runner, and the
	// "fallback" one is no longer configured: neither is fetched.
	for _, c := range []string{"elsewhere", "fallback", "no-such-context"} {
		_, _, err := runRepoOutput(t, owner, "status", "secret", "--log", "--context", c)
		if !errors.Is(err, backend.ErrNoRunLog) {
			t.Fatalf("context %q: err = %v", c, err)
		}
	}
	if _, err := be.RunLog(ctx, "secret", "https://other.example.test/build/7", 0); !errors.Is(err, backend.ErrNoRunLog) {
		t.Fatalf("link outside the runners: err = %v", err)
	}
	if _, err := be.RunLog(ctx, "secret", strings.Replace(testRunner, "ci.", "ci.evil.", 1)+"/runs/secret/1", 0); !errors.Is(err, backend.ErrNoRunLog) {
		t.Fatalf("lookalike host: err = %v", err)
	}

	// A redirect from the runner is not followed.
	before := len(runner.hits)
	if _, err := be.RunLog(ctx, "secret", testRunner+"/redirect", 0); !errors.Is(err, backend.ErrRunLogUnavailable) {
		t.Fatalf("redirect: err = %v", err)
	}
	if got := runner.hits[before:]; len(got) != 1 || got[0] != "/redirect" {
		t.Fatalf("redirect was followed: %v", got)
	}

	// A pruned run, and a runner that is gone, are both "unavailable".
	if err := store.FromContext(ctx).SetCommitStatus(ctx, db.FromContext(ctx), rr.ID(), shas["secret"],
		"sprinkle-runner", "success", "", testRunner+"/runs/secret/gone", proto.UserFromContext(owner).ID()); err != nil {
		t.Fatal(err)
	}
	if _, _, err := runRepoOutput(t, owner, "status", "secret", "--log"); !errors.Is(err, backend.ErrRunLogUnavailable) {
		t.Fatalf("pruned run: err = %v", err)
	}

	// With both runners configured there are two logs, and the command
	// asks which.
	if err := store.FromContext(ctx).SetCommitStatus(ctx, db.FromContext(ctx), rr.ID(), shas["secret"],
		"sprinkle-runner", "success", "", testRunner+"/runs/secret/1", proto.UserFromContext(owner).ID()); err != nil {
		t.Fatal(err)
	}
	config.FromContext(ctx).Statuses.RunnerURL = testRunner + "=" + runner.URL + ", " + testFallback + "=" + runner.URL
	if _, _, err := runRepoOutput(t, owner, "status", "secret", "--log"); !errors.Is(err, backend.ErrAmbiguousRunLog) {
		t.Fatalf("two logs, no context: err = %v", err)
	}
	out, _, err := runRepoOutput(t, owner, "status", "secret", "--log", "--context", "fallback")
	if err != nil || out != "fallback log\n" {
		t.Fatalf("fallback log = %q, %v", out, err)
	}
}

func TestStatusLogNeedsReadAccess(t *testing.T) {
	ctx, _, _, runner := logFixture(t)
	runner.set("secret/1", "the log\n")
	stranger := withUser(t, ctx, backend.FromContext(ctx), "stranger", false)

	for name, c := range map[string]context.Context{"stranger": stranger, "anonymous": ctx} {
		_, _, missing := runRepoOutput(t, c, "status", "no-such-repo", "--log")
		out, errOut, err := runRepoOutput(t, c, "status", "secret", "--log")
		if err == nil || missing == nil || err.Error() != missing.Error() {
			t.Fatalf("%s: err = %v, want %v", name, err, missing)
		}
		if strings.Contains(out+errOut, "the log") {
			t.Fatalf("%s: log leaked", name)
		}
	}
	if len(runner.hits) != 0 {
		t.Fatalf("the runner was asked on behalf of callers without access: %v", runner.hits)
	}
}

func TestStatusLogFollowWaitsForAQueuedRun(t *testing.T) {
	ctx, owner, shas, runner := logFixture(t)
	oldEvery, oldStart := followEvery, followStartFor
	followEvery = time.Millisecond
	t.Cleanup(func() { followEvery, followStartFor = oldEvery, oldStart })

	rr, err := backend.FromContext(ctx).Repository(ctx, "open")
	if err != nil {
		t.Fatal(err)
	}
	// A commit nobody has reported on: without --follow that is an error
	// at once, and with it the command gives up after the start window.
	sha := commitInto(t, ctx, "open", "queued", "second")
	_ = shas
	if _, _, err := runRepoOutput(t, owner, "status", "open", sha, "--log"); err == nil {
		t.Fatal("--log on a commit with no statuses succeeded")
	}
	followStartFor = 20 * time.Millisecond
	_, _, err = runRepoOutput(t, owner, "status", "open", sha, "--follow")
	if err == nil || !strings.Contains(err.Error(), "no run was reported") {
		t.Fatalf("follow with no run ever reported: %v", err)
	}

	// The run is reported a little later: follow picks it up and prints it.
	followStartFor = 10 * time.Second
	runner.set("open/9", "queued, then ran\n")
	// The run is reported between the third and fourth look. Doing it from
	// the pause keeps the write off the command's own reads.
	oldPause := followPause
	t.Cleanup(func() { followPause = oldPause })
	looks := 0
	followPause = func(context.Context) error {
		if looks++; looks == 3 {
			if err := store.FromContext(ctx).SetCommitStatus(ctx, db.FromContext(ctx), rr.ID(), sha,
				"sprinkle-runner", "success", "", testRunner+"/runs/open/9", proto.UserFromContext(owner).ID()); err != nil {
				t.Error(err)
			}
		}
		return nil
	}
	out, _, err := runRepoOutput(t, owner, "status", "open", sha, "--follow")
	if err != nil || out != "queued, then ran\n" {
		t.Fatalf("followed queued run = %q, %v", out, err)
	}
}
