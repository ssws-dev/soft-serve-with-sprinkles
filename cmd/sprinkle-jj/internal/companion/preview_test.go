package companion

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ssws.dev/soft/cmd/sprinkle-jj/internal/jjtest"
	"ssws.dev/soft/pkg/cigrant"
)

// committedAt is the committer time jjtest gives every jj commit.
var committedAt = time.Unix(1700000200, 0)

type listed struct {
	CI    bool      `json:"ci"`
	Auto  bool      `json:"auto"`
	Users []wipUser `json:"users"`
	raw   string
}

func (w *world) listed(token string) listed {
	w.t.Helper()
	a := w.call(http.MethodGet, token, "/jj/v1/repos/"+appRepo+"/wip")
	out := listed{raw: a.Raw}
	if err := json.Unmarshal([]byte(a.Raw), &out); err != nil {
		w.t.Fatalf("wip: %d %s", a.Code, a.Raw)
	}
	return out
}

func (l listed) commit(id string) *wipCommit {
	for _, u := range l.Users {
		for _, s := range u.Stacks {
			for i := range s.Commits {
				if s.Commits[i].ID == id {
					return &s.Commits[i]
				}
			}
		}
	}
	return nil
}

// rewrite gives alice a new version of change B on c1, as an amend would,
// with jj's empty commit on top, and runs the sync.
func (w *world) rewrite(alice provisioned, c1, content string) string {
	w.t.Helper()
	w.work.Checkout(c1)
	w.work.Write("two.txt", content)
	id := w.work.JJCommit("add two.txt\n", changeB)
	top := w.work.JJCommit("", changeC)
	w.show(alice.Repo, jjtest.View{Bookmarks: w.bookmarks(alice.Repo), Heads: []string{top}, WorkingCopies: map[string]string{"default": top}})
	w.svc.Tick()
	return id
}

const previewBase = "https://ci.example/preview/team__app/20261227-000000-aaaaaaaa-0001"

func TestPreviewLinkOpensThatRunAndFollowsTheChange(t *testing.T) {
	w, alice, c1, c2, _ := inProgress(t)
	withRunner(t, w)
	w.svc.grantSecret = "grant-secret"
	w.send("POST", aliceToken, ciPath(c2, "ci"), "")
	if c := w.listed(aliceToken).commit(c2); c == nil || c.Preview != nil {
		t.Fatalf("a preview before anything was built: %+v", c)
	}
	a := w.send("POST", svcRunnerToken, ciPath(c2, "status"),
		`{"state":"success","target_url":"https://ci.example/runs/team__app/r1","preview_url":"`+previewBase+`"}`)
	if a.Code != http.StatusCreated {
		t.Fatalf("%d %s", a.Code, a.Raw)
	}
	l := w.listed(bobToken)
	c := l.commit(c2)
	if c == nil || c.Preview == nil || !c.Preview.Current || c.Preview.Commit != c2 {
		t.Fatalf("after a build: %+v", c)
	}
	// The link is the bare address, a grant for that run's preview, and a
	// slash, so the site's relative links stay below the grant.
	rest, ok := strings.CutPrefix(c.Preview.URL, previewBase+"/")
	if !ok || !strings.HasSuffix(rest, "/") || strings.Count(rest, "/") != 1 {
		t.Fatalf("link: %q", c.Preview.URL)
	}
	g := strings.TrimSuffix(rest, "/")
	run := "team__app/20261227-000000-aaaaaaaa-0001"
	exp, ok := cigrant.Verify("grant-secret", cigrant.PreviewScope(run), g, time.Now())
	if !ok || exp.Unix() != c.Preview.Expires || time.Until(exp) < 23*time.Hour || time.Until(exp) > 25*time.Hour {
		t.Errorf("the link's grant: ok=%v, until %v, list says %d", ok, exp, c.Preview.Expires)
	}
	for name, scope := range map[string]string{"the repository's runs": appRepo, "its work in progress": cigrant.WipScope(appRepo),
		"another run's preview": cigrant.PreviewScope("team__app/other")} {
		if _, ok := cigrant.Verify("grant-secret", scope, g, time.Now()); ok {
			t.Errorf("the preview grant opens %s", name)
		}
	}
	// The bare address is the service's to keep: it goes out only with a grant.
	if strings.Contains(l.raw, previewBase+`"`) || c.CI == nil || c.CI.Preview != "" {
		t.Errorf("the bare address was sent out: %s", l.raw)
	}
	if stored, _ := w.svc.ci.get(appRepo, c2); stored.Preview != previewBase || stored.ChangeID != changeB {
		t.Errorf("stored: %+v", stored)
	}

	// The change is rewritten: a new commit, which has not been run. It
	// shows the earlier version's result and preview, and says so.
	c3 := w.rewrite(alice, c1, "second version\n")
	c = w.listed(aliceToken).commit(c3)
	if c == nil || c.CI == nil || c.CI.State != "success" || c.CI.Commit != c2 {
		t.Fatalf("the new version's run: %+v", c)
	}
	if c.Preview == nil || c.Preview.Current || c.Preview.Commit != c2 || !strings.HasPrefix(c.Preview.URL, previewBase+"/") {
		t.Fatalf("the new version's preview: %+v", c.Preview)
	}
	// Its own run, while it is under way and when it built nothing, shows
	// as its own; the preview is still the earlier one.
	w.send("POST", aliceToken, ciPath(c3, "ci"), "")
	c = w.listed(aliceToken).commit(c3)
	if c.CI == nil || c.CI.State != "pending" || c.CI.Commit != "" || c.Preview == nil || c.Preview.Current {
		t.Fatalf("while the new version runs: %+v %+v", c.CI, c.Preview)
	}
	w.send("POST", svcRunnerToken, ciPath(c3, "status"), `{"state":"failure"}`)
	c = w.listed(aliceToken).commit(c3)
	if c.CI.State != "failure" || c.Preview == nil || c.Preview.Commit != c2 {
		t.Fatalf("after a run that built nothing: %+v %+v", c.CI, c.Preview)
	}
	// And once it has built one, the preview is its own.
	second := "https://ci.example/preview/team__app/20261227-000000-bbbbbbbb-0002"
	w.send("POST", svcRunnerToken, ciPath(c3, "status"), `{"state":"success","preview_url":"`+second+`"}`)
	c = w.listed(aliceToken).commit(c3)
	if c.Preview == nil || !c.Preview.Current || c.Preview.Commit != c3 || !strings.HasPrefix(c.Preview.URL, second+"/") {
		t.Fatalf("after its own build: %+v", c.Preview)
	}
	// Another change's commit gets none of this.
	if c := w.listed(aliceToken).commit(c1); c != nil && (c.CI != nil || c.Preview != nil) {
		t.Errorf("another change shows %+v %+v", c.CI, c.Preview)
	}

	// Without the grant secret there is no link that would open.
	w.svc.grantSecret = ""
	if c := w.listed(aliceToken).commit(c3); c.Preview != nil {
		t.Errorf("a preview link with no grant secret: %+v", c.Preview)
	}
}

func TestPreviewAddressHasToBeARunnersPreview(t *testing.T) {
	w, _, _, c2, _ := inProgress(t)
	withRunner(t, w)
	w.svc.grantSecret = "grant-secret"
	for _, bad := range []string{
		"javascript:alert(1)//preview/a/b",
		"https://ci.example/runs/team__app/r1",
		"https://ci.example/preview/team__app",
		"https://ci.example/preview/team__app/r1/",
		"https://ci.example/preview/team__app/r1?x=1",
		"https://ci.example/preview/team__app/r1#x",
		"https://user@ci.example/preview/team__app/r1",
		"https://ci.example/preview/../r1",
		"/preview/team__app/r1",
	} {
		body, _ := json.Marshal(map[string]string{"state": "success", "preview_url": bad})
		if a := w.send("POST", svcRunnerToken, ciPath(c2, "status"), string(body)); a.Code != http.StatusCreated {
			t.Fatalf("%s: %d %s", bad, a.Code, a.Raw)
		}
		if c := w.listed(aliceToken).commit(c2); c == nil || c.Preview != nil {
			t.Errorf("%s was taken for a preview: %+v", bad, c.Preview)
		}
		if stored, _ := w.svc.ci.get(appRepo, c2); stored.Preview != "" {
			t.Errorf("%s was stored", bad)
		}
	}
}

func autoPath() string { return "/jj/v1/repos/" + appRepo + "/wip/auto" }

func TestChangesRunByThemselvesOnlyWhereSwitchedOn(t *testing.T) {
	w, alice, c1, c2, _ := inProgress(t)
	f := withRunner(t, w)
	now := committedAt.Add(-time.Minute)
	w.svc.now = func() time.Time { return now }
	jobs := func() int { f.mu.Lock(); defer f.mu.Unlock(); return len(f.jobs) }

	// Off until somebody who may push switches it on.
	now = committedAt.Add(time.Hour)
	w.svc.Tick()
	if jobs() != 0 || w.listed(aliceToken).Auto {
		t.Fatalf("ran by itself with nothing switched on (%d jobs)", jobs())
	}
	now = committedAt.Add(-time.Minute)
	if a := w.send("POST", bobToken, autoPath(), `{"on":true}`); a.Code != http.StatusOK || a.Raw != `{"auto":true}` {
		t.Fatalf("switching on: %d %s", a.Code, a.Raw)
	}
	if !w.listed(aliceToken).Auto {
		t.Error("the list does not say it is on")
	}
	// A change still being worked on is left alone.
	now = committedAt.Add(30 * time.Second)
	w.svc.Tick()
	if jobs() != 0 {
		t.Fatalf("a change written 30 seconds ago was run")
	}
	now = committedAt.Add(61 * time.Second)
	w.svc.Tick()
	if jobs() != 1 {
		t.Fatalf("%d jobs after the change had been still for a minute", jobs())
	}
	if job := f.jobs[0]; job["sha"] != c2 || job["ref"] != "refs/heads/wip/"+changeB[:12] || job["source"] != "jj" {
		t.Errorf("job: %v", job)
	}
	if c := w.listed(aliceToken).commit(c2); c.CI == nil || c.CI.State != "pending" || c.CI.By != AutoBy {
		t.Errorf("list shows %+v", c.CI)
	}
	// Once asked for, a version is not asked for again: not while it runs,
	// not after its result, whatever that was.
	w.svc.Tick()
	w.send("POST", svcRunnerToken, ciPath(c2, "status"), `{"state":"failure"}`)
	now = now.Add(time.Hour)
	w.svc.Tick()
	if jobs() != 1 {
		t.Fatalf("%d jobs for one version", jobs())
	}
	if c := w.listed(aliceToken).commit(c2); c.CI.By != AutoBy {
		t.Errorf("the result lost who asked: %+v", c.CI)
	}
	// A new version is.
	c3 := w.rewrite(alice, c1, "second version\n")
	if jobs() != 2 || f.jobs[1]["sha"] != c3 {
		t.Fatalf("the new version: %d jobs, %v", jobs(), f.jobs)
	}

	// The runner cannot be asked: nothing is noted, and it is not tried
	// again on every round.
	f.mu.Lock()
	f.code = http.StatusTooManyRequests
	f.mu.Unlock()
	c4 := w.rewrite(alice, c1, "third version\n")
	w.svc.Tick()
	w.svc.Tick()
	if jobs() != 3 {
		t.Fatalf("a refused run was asked for %d times in a row", jobs()-2)
	}
	if c := w.listed(aliceToken).commit(c4); c.CI == nil || c.CI.Commit != c3 {
		t.Errorf("a run that never started shows as %+v", c.CI)
	}
	f.mu.Lock()
	f.code = http.StatusAccepted
	f.mu.Unlock()
	now = now.Add(autoRetry + time.Second)
	w.svc.Tick()
	if jobs() != 4 || f.jobs[3]["sha"] != c4 {
		t.Fatalf("after the wait: %d jobs", jobs())
	}

	// It stays on over a restart, and off means off.
	w.start()
	f = withRunner(t, w)
	w.svc.now = func() time.Time { return now }
	if !w.listed(aliceToken).Auto {
		t.Error("switched off by a restart")
	}
	if a := w.send("POST", aliceToken, autoPath(), `{"on":false}`); a.Code != http.StatusOK || a.Raw != `{"auto":false}` {
		t.Fatalf("switching off: %d %s", a.Code, a.Raw)
	}
	w.rewrite(alice, c1, "fourth version\n")
	if jobs() != 0 || w.listed(aliceToken).Auto {
		t.Errorf("ran by itself after being switched off")
	}
	if data, _ := os.ReadFile(filepath.Join(w.state, "ci-auto.json")); strings.Contains(string(data), appRepo) {
		t.Errorf("still on file: %s", data)
	}
}

func TestRunningByItselfLeavesOlderAndUnfinishedWorkAlone(t *testing.T) {
	w, alice, c1, _, _ := inProgress(t)
	f := withRunner(t, w)
	// Switched on after the change was written: it is not run.
	now := committedAt.Add(time.Hour)
	w.svc.now = func() time.Time { return now }
	w.send("POST", aliceToken, autoPath(), `{"on":true}`)
	now = now.Add(time.Hour)
	w.svc.Tick()
	if len(f.jobs) != 0 {
		t.Fatalf("work from before it was switched on was run: %v", f.jobs)
	}
	// Switching it on again does not move the line back.
	w.send("POST", bobToken, autoPath(), `{"on":true}`)
	if got := w.svc.auto.get(appRepo); got.By != "alice" {
		t.Errorf("switched on twice: %+v", got)
	}
	// A change with no description yet is not finished enough to run.
	w.send("POST", aliceToken, autoPath(), `{"on":false}`)
	now = committedAt.Add(-time.Hour)
	w.send("POST", aliceToken, autoPath(), `{"on":true}`)
	now = committedAt.Add(time.Hour)
	w.work.Checkout(c1)
	w.work.Write("draft.txt", "no description yet\n")
	draft := w.work.JJCommit("", changeC)
	w.show(alice.Repo, jjtest.View{Bookmarks: w.bookmarks(alice.Repo), Heads: []string{draft}, WorkingCopies: map[string]string{"default": draft}})
	w.svc.Tick()
	if w.listed(aliceToken).commit(draft) == nil {
		t.Fatal("the undescribed change is not in the list")
	}
	if len(f.jobs) != 0 {
		t.Errorf("an undescribed change was run: %v", f.jobs)
	}
}

func TestSwitchingRefusals(t *testing.T) {
	w, _, _, _, _ := inProgress(t)
	// With no runner there is nothing to switch.
	if a := w.send("POST", aliceToken, autoPath(), `{"on":true}`); a.Code != http.StatusNotFound || a.Raw != `{"error":"not found"}` {
		t.Errorf("no runner: %d %s", a.Code, a.Raw)
	}
	withRunner(t, w)
	for name, c := range map[string]struct{ method, token, path string }{
		"no token":                   {"POST", "", autoPath()},
		"a token that is not one":    {"POST", "nope", autoPath()},
		"somebody who may not push":  {"POST", carolToken, autoPath()},
		"a repository not used here": {"POST", bobToken, "/jj/v1/repos/team/other/wip/auto"},
		"a repository that is not":   {"POST", bobToken, "/jj/v1/repos/team/none/wip/auto"},
		"reading it":                 {"GET", aliceToken, autoPath()},
	} {
		if a := w.send(c.method, c.token, c.path, `{"on":true}`); a.Code != http.StatusNotFound || a.Raw != `{"error":"not found"}` {
			t.Errorf("%s: %d %s", name, a.Code, a.Raw)
		}
	}
	for _, body := range []string{``, `{}`, `{"on":"yes"}`, `not json`} {
		if a := w.send("POST", aliceToken, autoPath(), body); a.Code != http.StatusBadRequest {
			t.Errorf("%q: %d %s", body, a.Code, a.Raw)
		}
	}
	if w.listed(aliceToken).Auto {
		t.Error("something switched it on")
	}
}
