package runner

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"ssws.dev/soft/pkg/cigrant"
)

// bundleOf makes a commit on top of origin's main that origin does not
// have, and returns its SHA and a bundle of it under refs/ci/<sha>, as the
// jj companion serves one.
func bundleOf(t *testing.T, origin string) (sha string, bundle []byte) {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com",
			"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	run("clone", "-q", "-b", "main", origin, ".")
	if err := os.WriteFile(filepath.Join(dir, "wip.txt"), []byte("not on a branch\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, ".github", "workflows"), 0o755); err != nil {
		t.Fatal(err)
	}
	wf := "name: ci\non: push\njobs:\n  t:\n    runs-on: ubuntu-latest\n    steps:\n      - run: true\n"
	if err := os.WriteFile(filepath.Join(dir, ".github", "workflows", "ci.yml"), []byte(wf), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", ".")
	run("commit", "-qm", "in progress")
	sha = run("rev-parse", "HEAD")
	run("update-ref", "refs/ci/"+sha, sha)
	file := filepath.Join(t.TempDir(), "c.bundle")
	run("bundle", "create", file, "refs/ci/"+sha)
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	return sha, data
}

// A change in progress is in no repository the runner can clone: the
// workspace is built from the bundle, and is at that commit on a branch.
func TestCheckoutWorkspaceFromABundle(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	origin, base := seedOriginRepo(t)
	sha, data := bundleOf(t, origin)
	file := filepath.Join(t.TempDir(), "c.bundle")
	if err := os.WriteFile(file, data, 0o600); err != nil {
		t.Fatal(err)
	}
	src := t.TempDir()
	job := Job{Repo: "owner/repo", Ref: "refs/heads/wip/kkmpptxzrspx", SHA: sha, Source: SourceJJ}
	// An origin that cannot be reached: nothing is fetched from it.
	if err := checkoutWorkspace(context.Background(), src, "http://127.0.0.1:1/nope.git", file, job, io.Discard); err != nil {
		t.Fatalf("checkoutWorkspace: %v", err)
	}
	git := func(args ...string) string {
		out, err := exec.Command("git", append([]string{"-C", src}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	if got := git("rev-parse", "HEAD"); got != sha {
		t.Errorf("HEAD = %s, want %s", got, sha)
	}
	if got := git("symbolic-ref", "HEAD"); got != job.Ref {
		t.Errorf("HEAD is on %s, want %s", got, job.Ref)
	}
	if got := git("rev-parse", "HEAD~1"); got != base {
		t.Errorf("parent = %s, want the forge's %s", got, base)
	}
	if _, err := os.Stat(filepath.Join(src, "wip.txt")); err != nil {
		t.Errorf("the change's file is not checked out: %v", err)
	}

	// A bundle that does not hold the commit asked for is an error, not a
	// run of something else.
	other := t.TempDir()
	job.SHA = strings.Repeat("1", 40)
	if err := checkoutWorkspace(context.Background(), other, origin, file, job, io.Discard); err == nil {
		t.Error("a bundle without the commit was accepted")
	}
}

func TestFetchBundle(t *testing.T) {
	const sha = testSHA
	var gotPath, gotAuth string
	code := http.StatusOK
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotAuth = r.URL.Path, r.Header.Get("Authorization")
		w.WriteHeader(code)
		_, _ = io.WriteString(w, "bundle bytes")
	}))
	defer stub.Close()
	job := Job{Repo: "owner/repo", Ref: "refs/heads/wip/x", SHA: sha, Source: SourceJJ}
	e := &ActExecutor{JJURL: stub.URL + "/", JJToken: "ss_tok"}
	file := filepath.Join(t.TempDir(), "b")
	if err := e.fetchBundle(context.Background(), job, file); err != nil {
		t.Fatal(err)
	}
	if gotPath != "/jj/v1/repos/owner/repo/wip/"+sha+"/bundle" || gotAuth != "token ss_tok" {
		t.Errorf("asked %s with %q", gotPath, gotAuth)
	}
	if data, _ := os.ReadFile(file); string(data) != "bundle bytes" {
		t.Errorf("file holds %q", data)
	}

	code = http.StatusNotFound
	err := e.fetchBundle(context.Background(), job, filepath.Join(t.TempDir(), "b"))
	if err == nil || strings.Contains(err.Error(), "ss_tok") {
		t.Errorf("a refusal gave %v", err)
	}
	// A runner with no forge address or token cannot run such a job, and
	// says so before asking anybody.
	gotPath = ""
	if err := (&ActExecutor{}).fetchBundle(context.Background(), job, filepath.Join(t.TempDir(), "b")); err == nil || gotPath != "" {
		t.Errorf("unconfigured: err=%v, asked %q", err, gotPath)
	}
}

// The forge keeps no status for a commit it does not have, so a change in
// progress reports to the jj companion, at the same address.
func TestStatusReporterForAChangeInProgress(t *testing.T) {
	var mu sync.Mutex
	var paths, states []string
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var p struct {
			State string `json:"state"`
		}
		_ = json.NewDecoder(r.Body).Decode(&p)
		mu.Lock()
		paths, states = append(paths, r.Method+" "+r.URL.Path), append(states, p.State)
		mu.Unlock()
		w.WriteHeader(http.StatusCreated)
	}))
	defer stub.Close()
	rep := &StatusReporter{APIURL: stub.URL, Token: "ss_tok"}
	job := Job{Repo: "owner/repo", Ref: "refs/heads/wip/x", SHA: testSHA, Source: SourceJJ}
	rep.Report(context.Background(), job, "run1", "success", "passed")
	if rep.StillPending(context.Background(), job, "run1") {
		t.Error("a change in progress was reported as still pending on the forge")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(paths) != 1 || paths[0] != "POST /jj/v1/repos/owner/repo/wip/"+testSHA+"/status" || states[0] != "success" {
		t.Errorf("calls: %v %v", paths, states)
	}
}

func TestJobSource(t *testing.T) {
	job := Job{Repo: "owner/repo", Ref: "refs/heads/wip/x", SHA: testSHA, Source: SourceJJ}
	if err := job.Validate(); err != nil {
		t.Errorf("jj: %v", err)
	}
	job.Source = "elsewhere"
	if err := job.Validate(); err == nil {
		t.Error("an unknown source was accepted")
	}
	// A push from the forge says nothing about a source, and its stored
	// form stays what it was.
	data, _ := json.Marshal(Job{Repo: "owner/repo", Ref: "refs/heads/main", SHA: testSHA})
	if strings.Contains(string(data), "source") {
		t.Errorf("a plain job is stored as %s", data)
	}
}

// wipRun records a run of a change in progress for repo and returns its ID.
func (f *accessFixture) wipRun(repo string) string {
	f.t.Helper()
	before := map[string]bool{}
	for _, run := range f.runner.ListRuns(0) {
		before[run.ID] = true
	}
	f.runner.runOne(context.Background(), Job{Repo: repo, Ref: "refs/heads/wip/kkmpptxzrspx", SHA: testSHA, Source: SourceJJ})
	for _, run := range f.runner.ListRuns(0) {
		if !before[run.ID] {
			return run.ID
		}
	}
	f.t.Fatalf("no run recorded for %s", repo)
	return ""
}

// The run of a change in progress shows unpublished work. Being able to
// read the repository, or the repository being open to everyone, does not
// open it: only a grant for the repository's work-in-progress scope does.
func TestRunsOfChangesInProgressNeedTheirOwnGrant(t *testing.T) {
	f := newAccessFixture(t)
	for _, repo := range []string{"team/open", "team/secret"} {
		plain := f.runs[repo]
		wip := f.wipRun(repo)
		reader := visitor{grant: f.grant(repo, time.Hour)}
		pusher := visitor{grant: f.grant(cigrant.WipScope(repo), time.Hour)}
		missing := observed(f.get(visitor{}, "/runs/"+repoDir(repo)+"/20200101-000000-00000000-0001?raw=1"))
		for _, route := range runRoutes {
			if route == "/runs/%s" {
				continue // redirects for a grant in the address; the others answer in place
			}
			path := routePath(route, wip)
			for name, v := range map[string]visitor{"nobody": {}, "a reader of the repository": reader} {
				if w := f.get(v, path); w.Code != http.StatusNotFound {
					t.Errorf("%s, %s, %s: got %d", repo, name, route, w.Code)
				}
			}
			if w := f.get(pusher, path); w.Code == http.StatusNotFound && !strings.Contains(route, "artifacts/") {
				t.Errorf("%s, %s: a work-in-progress grant did not open the run", repo, route)
			}
		}
		if got := observed(f.get(visitor{}, "/runs/"+wip+"?raw=1")); got != missing {
			t.Errorf("%s: a hidden work-in-progress run is told apart from a missing one:\n%s\n--- vs ---\n%s", repo, got, missing)
		}
		for name, v := range map[string]visitor{"nobody": {}, "a reader of the repository": reader} {
			if strings.Contains(f.get(v, "/runs").Body.String(), "wip/kkmpptxzrspx") {
				t.Errorf("%s: the run list shows the work-in-progress run to %s", repo, name)
			}
		}
		if !strings.Contains(f.get(pusher, "/runs").Body.String(), "wip/kkmpptxzrspx") {
			t.Errorf("%s: the run list hides the run from someone with the work-in-progress grant", repo)
		}
		// The work-in-progress grant is for those runs, not a second key to
		// the repository's ordinary ones.
		if repo == "team/secret" {
			if w := f.get(pusher, "/runs/"+plain+"?raw=1"); w.Code != http.StatusNotFound {
				t.Errorf("a work-in-progress grant opened an ordinary run of a private repository (%d)", w.Code)
			}
		}
		// The forge is never asked whether the scope is open to everyone.
		if n := f.forge.askedFor(cigrant.WipScope(repo)); n != 0 {
			t.Errorf("%s: the forge was asked about the work-in-progress scope %d times", repo, n)
		}
	}
}

// The whole path of a change in progress through the runner, with a script
// in act's place: the trigger names the source, the commit comes from the
// companion's bundle, act runs in a checkout of it, and both statuses go to
// the companion, none to the forge.
func TestAChangeInProgressRunsEndToEnd(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	origin, _ := seedOriginRepo(t)
	sha, bundle := bundleOf(t, origin)

	var mu sync.Mutex
	var calls []string
	forge := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "token ss_tok" {
			http.NotFound(w, r)
			return
		}
		var p struct {
			State string `json:"state"`
		}
		_ = json.NewDecoder(r.Body).Decode(&p)
		mu.Lock()
		calls = append(calls, strings.TrimSpace(r.Method+" "+r.URL.Path+" "+p.State))
		mu.Unlock()
		switch r.URL.Path {
		case "/jj/v1/repos/owner/repo/wip/" + sha + "/bundle":
			_, _ = w.Write(bundle)
		case "/jj/v1/repos/owner/repo/wip/" + sha + "/status":
			w.WriteHeader(http.StatusCreated)
		default:
			http.NotFound(w, r)
		}
	}))
	defer forge.Close()

	work := t.TempDir()
	act := filepath.Join(work, "act")
	script := "#!/bin/sh\necho \"head=$(git rev-parse HEAD)\"\necho \"ref=$(git symbolic-ref HEAD)\"\necho \"file=$(cat wip.txt)\"\n"
	if err := os.WriteFile(act, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	executor := &ActExecutor{
		CloneURL: "http://127.0.0.1:1/{repo}.git", // not reachable: nothing may be cloned from it
		ActBin:   act, ActImage: "img", TmpDir: filepath.Join(work, "tmp"), LockDir: filepath.Join(work, "locks"),
		JJURL: forge.URL, JJToken: "ss_tok",
	}
	if err := os.MkdirAll(executor.TmpDir, 0o755); err != nil {
		t.Fatal(err)
	}
	r := New(Config{Concurrency: 1, Workdir: work}, executor, &StatusReporter{APIURL: forge.URL, Token: "ss_tok"}, nil)
	r.Start(context.Background())
	defer r.Close()
	srv := httptest.NewServer((&Server{Runner: r, TriggerSecret: "shh", Access: &Access{Public: true}}).Handler())
	defer srv.Close()

	body := `{"repo":"owner/repo","ref":"refs/heads/wip/kkmpptxzrspx","sha":"` + sha + `","source":"jj"}`
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/trigger", strings.NewReader(body))
	req.Header.Set(TriggerSecretHeader, "shh")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close() //nolint:errcheck
	if res.StatusCode != http.StatusAccepted {
		t.Fatalf("trigger: %d", res.StatusCode)
	}
	waitFor(t, "the run to finish", func() bool { return len(r.ListRuns(0)) == 1 })
	run := r.ListRuns(0)[0]
	if run.State != "success" || run.Source != SourceJJ {
		t.Errorf("run: state %s, source %q", run.State, run.Source)
	}
	logPath, _ := r.LogPath(run.ID)
	log, _ := os.ReadFile(logPath)
	for _, want := range []string{"head=" + sha, "ref=refs/heads/wip/kkmpptxzrspx", "file=not on a branch"} {
		if !strings.Contains(string(log), want) {
			t.Errorf("log lacks %q:\n%s", want, log)
		}
	}
	waitFor(t, "both statuses", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(calls) == 3
	})
	mu.Lock()
	defer mu.Unlock()
	base := "/jj/v1/repos/owner/repo/wip/" + sha
	want := []string{"POST " + base + "/status pending", "GET " + base + "/bundle", "POST " + base + "/status success"}
	if strings.Join(calls, "\n") != strings.Join(want, "\n") {
		t.Errorf("calls:\n%s\nwant:\n%s", strings.Join(calls, "\n"), strings.Join(want, "\n"))
	}
}
