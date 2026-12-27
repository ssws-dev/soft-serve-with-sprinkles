package companion

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"ssws.dev/soft/pkg/cigrant"
)

// fakeRunner stands in for sprinkle-runner's POST /trigger.
type fakeRunner struct {
	*httptest.Server
	mu     sync.Mutex
	jobs   []map[string]string
	secret []string
	code   int
}

func withRunner(t *testing.T, w *world) *fakeRunner {
	t.Helper()
	f := &fakeRunner{code: http.StatusAccepted}
	f.Server = httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/trigger" || r.Method != http.MethodPost {
			http.NotFound(rw, r)
			return
		}
		var job map[string]string
		_ = json.NewDecoder(r.Body).Decode(&job)
		f.mu.Lock()
		f.jobs = append(f.jobs, job)
		f.secret = append(f.secret, r.Header.Get(TriggerSecretHeader))
		code := f.code
		f.mu.Unlock()
		rw.WriteHeader(code)
	}))
	t.Cleanup(f.Close)
	w.svc.runner, w.svc.runnerSecret = f.URL, "shh"
	return f
}

func (w *world) send(method, token, path, body string) answer {
	w.t.Helper()
	req, err := http.NewRequest(method, w.srv.URL+path, strings.NewReader(body))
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

func ciPath(id, what string) string { return "/jj/v1/repos/" + appRepo + "/wip/" + id + "/" + what }

// ciOf reads the run the list shows for commit id, and whether the list
// says changes can be run at all.
func (w *world) ciOf(token, id string) (st *ciStatus, on bool) {
	w.t.Helper()
	a := w.call(http.MethodGet, token, "/jj/v1/repos/"+appRepo+"/wip")
	var out struct {
		CI    bool      `json:"ci"`
		Users []wipUser `json:"users"`
	}
	if err := json.Unmarshal([]byte(a.Raw), &out); err != nil {
		w.t.Fatalf("wip: %d %s", a.Code, a.Raw)
	}
	for _, u := range out.Users {
		for _, s := range u.Stacks {
			for _, c := range s.Commits {
				if c.ID == id {
					return c.CI, out.CI
				}
			}
		}
	}
	return nil, out.CI
}

func TestCIIsOffWithoutARunner(t *testing.T) {
	w, _, _, c2, _ := inProgress(t)
	if st, on := w.ciOf(aliceToken, c2); on || st != nil {
		t.Errorf("list says ci=%v %+v with no runner", on, st)
	}
	for _, c := range []struct{ method, what string }{{"POST", "ci"}, {"GET", "bundle"}, {"POST", "status"}} {
		a := w.send(c.method, aliceToken, ciPath(c2, c.what), `{"state":"success"}`)
		if a.Code != http.StatusNotFound || a.Raw != `{"error":"not found"}` {
			t.Errorf("%s %s: %d %s", c.method, c.what, a.Code, a.Raw)
		}
	}
	if _, err := os.Stat(filepath.Join(w.state, "ci.json")); err == nil {
		t.Error("a result was stored with no runner")
	}
}

func TestCIRunAsksTheRunner(t *testing.T) {
	w, _, _, c2, _ := inProgress(t)
	f := withRunner(t, w)
	if st, on := w.ciOf(aliceToken, c2); !on || st != nil {
		t.Fatalf("before: ci=%v %+v", on, st)
	}
	a := w.send("POST", aliceToken, ciPath(c2, "ci"), "")
	if a.Code != http.StatusAccepted {
		t.Fatalf("%d %s", a.Code, a.Raw)
	}
	if len(f.jobs) != 1 || f.secret[0] != "shh" {
		t.Fatalf("runner got %v with secrets %v", f.jobs, f.secret)
	}
	job := f.jobs[0]
	// The branch name is the change ID, so a rewrite of the change runs
	// under the same name.
	if job["repo"] != appRepo || job["sha"] != c2 || job["source"] != "jj" || job["ref"] != "refs/heads/wip/"+changeB[:12] {
		t.Errorf("job: %v", job)
	}
	st, _ := w.ciOf(bobToken, c2)
	if st == nil || st.State != "pending" || st.Description != "queued" || st.By != "alice" {
		t.Fatalf("list shows %+v", st)
	}
	// A second request while that one is under way is not passed on.
	if a := w.send("POST", bobToken, ciPath(c2, "ci"), ""); a.Code != http.StatusConflict {
		t.Errorf("second request: %d %s", a.Code, a.Raw)
	}
	if len(f.jobs) != 1 {
		t.Errorf("the runner was asked %d times", len(f.jobs))
	}
}

func TestCIRunAgainAfterAResultOrAStaleRun(t *testing.T) {
	w, _, _, c2, _ := inProgress(t)
	f := withRunner(t, w)
	w.send("POST", aliceToken, ciPath(c2, "ci"), "")
	// A run that has been pending for longer than any run takes is dead.
	w.svc.ci.put(appRepo, c2, ciStatus{State: "pending", UpdatedAt: time.Now().Add(-ciPendingFor - time.Minute).Unix()})
	if a := w.send("POST", aliceToken, ciPath(c2, "ci"), ""); a.Code != http.StatusAccepted {
		t.Fatalf("after a stale run: %d %s", a.Code, a.Raw)
	}
	if st, _ := w.ciOf(aliceToken, c2); st == nil || st.Description != "queued" {
		t.Errorf("stale run not replaced: %+v", st)
	}
	w.send("POST", svcRunnerToken, ciPath(c2, "status"), `{"state":"failure","description":"1 failed"}`)
	if a := w.send("POST", aliceToken, ciPath(c2, "ci"), ""); a.Code != http.StatusAccepted {
		t.Fatalf("after a result: %d %s", a.Code, a.Raw)
	}
	if len(f.jobs) != 3 {
		t.Errorf("the runner was asked %d times, want 3", len(f.jobs))
	}
}

// svcRunnerToken is the token the runner holds: one that may push, as the
// one it posts statuses to the forge with has to be.
const svcRunnerToken = bobToken

func TestCIRunWhenTheRunnerRefusesOrIsGone(t *testing.T) {
	w, _, _, c2, _ := inProgress(t)
	f := withRunner(t, w)
	f.code = http.StatusTooManyRequests
	if a := w.send("POST", aliceToken, ciPath(c2, "ci"), ""); a.Code != http.StatusBadGateway {
		t.Errorf("refused: %d %s", a.Code, a.Raw)
	}
	f.Close()
	if a := w.send("POST", aliceToken, ciPath(c2, "ci"), ""); a.Code != http.StatusBadGateway {
		t.Errorf("gone: %d %s", a.Code, a.Raw)
	}
	if st, _ := w.ciOf(aliceToken, c2); st != nil {
		t.Errorf("a run that never started shows as %+v", st)
	}
}

func TestCIReportShowsInTheListAndSurvivesARestart(t *testing.T) {
	w, _, _, c2, _ := inProgress(t)
	withRunner(t, w)
	w.send("POST", aliceToken, ciPath(c2, "ci"), "")
	a := w.send("POST", svcRunnerToken, ciPath(c2, "status"),
		`{"state":"pending","description":"act: workflows running","target_url":"https://ci.example/runs/1","context":"sprinkle-runner"}`)
	if a.Code != http.StatusCreated {
		t.Fatalf("%d %s", a.Code, a.Raw)
	}
	st, _ := w.ciOf(aliceToken, c2)
	if st == nil || st.State != "pending" || st.Description != "act: workflows running" || st.TargetURL != "https://ci.example/runs/1" || st.By != "alice" {
		t.Fatalf("running: %+v", st)
	}
	w.send("POST", svcRunnerToken, ciPath(c2, "status"), `{"state":"success","description":"passed","target_url":"javascript:alert(1)"}`)
	st, _ = w.ciOf(aliceToken, c2)
	if st == nil || st.State != "success" || st.TargetURL != "" || st.By != "alice" {
		t.Fatalf("done: %+v", st)
	}
	// With the runner's grant secret, the link carries a grant for the
	// repository's work in progress, and for nothing else.
	w.send("POST", svcRunnerToken, ciPath(c2, "status"), `{"state":"success","target_url":"https://ci.example/runs/1?x=1"}`)
	w.svc.grantSecret = "grant-secret"
	st, _ = w.ciOf(aliceToken, c2)
	u, err := url.Parse(st.TargetURL)
	if err != nil || u.Host != "ci.example" || u.Path != "/runs/1" || u.Query().Get("x") != "1" {
		t.Fatalf("link with a grant: %q", st.TargetURL)
	}
	g := u.Query().Get(cigrant.Param)
	if _, ok := cigrant.Verify("grant-secret", cigrant.WipScope(appRepo), g, time.Now()); !ok {
		t.Errorf("the link's grant %q is not one for the repository's work in progress", g)
	}
	if _, ok := cigrant.Verify("grant-secret", appRepo, g, time.Now()); ok {
		t.Error("the link's grant opens the repository's ordinary runs")
	}
	// What is stored stays bare: a grant is made when the list is read.
	if stored, _ := w.svc.ci.get(appRepo, c2); strings.Contains(stored.TargetURL, cigrant.Param+"=") {
		t.Errorf("a grant was stored: %q", stored.TargetURL)
	}
	w.start()
	withRunner(t, w)
	w.send("GET", aliceToken, "/jj/v1/repos/"+appRepo+"/wip", "") // the forge answers are asked again
	if st, _ := w.ciOf(aliceToken, c2); st == nil || st.State != "success" {
		t.Errorf("after a restart: %+v", st)
	}
	for _, body := range []string{`{"state":"great"}`, `{}`, `not json`} {
		if a := w.send("POST", svcRunnerToken, ciPath(c2, "status"), body); a.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", body, a.Code, a.Raw)
		}
	}
}

func TestCIBundleHoldsTheCommitWithItsHistory(t *testing.T) {
	w, _, c1, c2, _ := inProgress(t)
	withRunner(t, w)
	req, _ := http.NewRequest("GET", w.srv.URL+ciPath(c2, "bundle"), nil)
	req.Header.Set("Authorization", "token "+svcRunnerToken)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close() //nolint:errcheck
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status %d", res.StatusCode)
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "c.bundle")
	data, _ := io.ReadAll(res.Body)
	if err := os.WriteFile(file, data, 0o600); err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q")
	git("fetch", "-q", file, "+refs/ci/*:refs/ci/*")
	if got := git("rev-parse", "refs/ci/"+c2); got != c2 {
		t.Errorf("bundle ref is %s, want %s", got, c2)
	}
	// Whole history, so the checkout is an ordinary one.
	if got := git("rev-list", c2); got != c2+"\n"+c1+"\n"+w.base {
		t.Errorf("history: %q", got)
	}
	git("fsck", "--strict")
	if got := git("show", c2+":two.txt"); got == "" {
		t.Error("the change's file is not in the bundle")
	}
	// Nothing is left behind in the mirror.
	if out, _ := plainGit(w.svc.mirror(appRepo), "for-each-ref", "refs/ci"); len(bytes.TrimSpace(out)) != 0 {
		t.Errorf("refs left in the mirror: %s", out)
	}
}

func TestCIRefusals(t *testing.T) {
	w, _, _, c2, _ := inProgress(t)
	f := withRunner(t, w)
	absent := strings.Repeat("1", 40)
	for _, c := range []struct{ name, method, token, path string }{
		{"run, no token", "POST", "", ciPath(c2, "ci")},
		{"run, unknown token", "POST", "tok-nobody", ciPath(c2, "ci")},
		{"run, may only read", "POST", carolToken, ciPath(c2, "ci")},
		{"run, the service's read-only token", "POST", svcToken, ciPath(c2, "ci")},
		{"run, commit not there", "POST", aliceToken, ciPath(absent, "ci")},
		{"run, repository not used with jj", "POST", bobToken, "/jj/v1/repos/team/other/wip/" + c2 + "/ci"},
		{"run, with GET", "GET", aliceToken, ciPath(c2, "ci")},
		{"bundle, no token", "GET", "", ciPath(c2, "bundle")},
		{"bundle, may only read", "GET", carolToken, ciPath(c2, "bundle")},
		{"bundle, commit not there", "GET", aliceToken, ciPath(absent, "bundle")},
		{"bundle, with POST", "POST", aliceToken, ciPath(c2, "bundle")},
		{"status, no token", "POST", "", ciPath(c2, "status")},
		{"status, may only read", "POST", carolToken, ciPath(c2, "status")},
		{"status, commit not there", "POST", aliceToken, ciPath(absent, "status")},
		{"status, with GET", "GET", aliceToken, ciPath(c2, "status")},
	} {
		a := w.send(c.method, c.token, c.path, `{"state":"success"}`)
		if a.Code != http.StatusNotFound || a.Raw != `{"error":"not found"}` {
			t.Errorf("%s: %d %s", c.name, a.Code, a.Raw)
		}
	}
	if len(f.jobs) != 0 {
		t.Errorf("the runner was asked: %v", f.jobs)
	}
	if st, _ := w.ciOf(aliceToken, c2); st != nil {
		t.Errorf("a refused report was stored: %+v", st)
	}
}

func TestCIKeepsOnlyTheLatestResults(t *testing.T) {
	c := newCIStore(t.TempDir())
	for i := 0; i < ciKeep+5; i++ {
		id := strings.Repeat("0", 36) + string(rune('a'+i/26/26%26)) + string(rune('a'+i/26%26)) + string(rune('a'+i%26)) + "0"
		c.put("r", id, ciStatus{State: "success", UpdatedAt: int64(i)})
	}
	got := c.of("r")
	if len(got) != ciKeep {
		t.Fatalf("kept %d, want %d", len(got), ciKeep)
	}
	for _, st := range got {
		if st.UpdatedAt < 5 {
			t.Errorf("an old result (%d) was kept over a newer one", st.UpdatedAt)
		}
	}
}
