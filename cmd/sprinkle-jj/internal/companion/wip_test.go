package companion

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"ssws.dev/soft/cmd/sprinkle-jj/internal/jjtest"
)

type wipAnswer struct {
	ForgeRepo string    `json:"forge_repo"`
	Users     []wipUser `json:"users"`
}

func (w *world) wip(token string) (int, wipAnswer) {
	w.t.Helper()
	a := w.call(http.MethodGet, token, "/jj/v1/repos/"+appRepo+"/wip")
	var out wipAnswer
	if a.Code == http.StatusOK {
		if err := json.Unmarshal([]byte(a.Raw), &out); err != nil {
			w.t.Fatalf("wip: %v: %s", err, a.Raw)
		}
	}
	return a.Code, out
}

// inProgress gives alice a stack of two changes on main with a fresh empty
// working-copy commit on top, and bob nothing, and runs the sync.
func inProgress(t *testing.T) (w *world, alice provisioned, c1, c2, top string) {
	t.Helper()
	w = newWorld(t)
	alice = w.provision(aliceToken)
	w.provision(bobToken)
	c1 = w.change(w.base, "one.txt", changeA)
	c2 = w.change(c1, "two.txt", changeB)
	w.work.Checkout(c2)
	top = w.work.JJCommit("", changeC) // what jj leaves on top: empty, undescribed
	marks := w.bookmarks(alice.Repo)
	marks["feature"] = []string{c1}
	w.show(alice.Repo, jjtest.View{Bookmarks: marks, Heads: []string{top}, WorkingCopies: map[string]string{"default": top}})
	w.svc.Tick()
	return w, alice, c1, c2, top
}

func TestWipListsWhatIsOnNoBranch(t *testing.T) {
	w, _, c1, c2, _ := inProgress(t)
	// The sync pushed the bookmark, so c1 is on a branch now and c2 is not.
	w.wantBranch("feature", c1, "the bookmarked change")
	code, got := w.wip(bobToken) // anyone who may push sees everyone's
	if code != http.StatusOK || got.ForgeRepo != appRepo || len(got.Users) != 2 {
		t.Fatalf("%d %+v", code, got)
	}
	alice, bob := got.Users[0], got.Users[1]
	if alice.User != "alice" || bob.User != "bob" {
		t.Fatalf("users: %s, %s", alice.User, bob.User)
	}
	if len(bob.Stacks) != 0 || len(bob.Bookmarks) != 0 {
		t.Errorf("bob has nothing in progress, got %+v", bob)
	}
	if len(alice.Stacks) != 1 {
		t.Fatalf("alice's stacks: %+v", alice.Stacks)
	}
	st := alice.Stacks[0]
	// Only c2: c1 is on a branch, and the empty commit on top is not work.
	if len(st.Commits) != 1 || st.Commits[0].ID != c2 {
		t.Fatalf("stack: %+v", st.Commits)
	}
	c := st.Commits[0]
	if c.ChangeID != changeB || c.Subject != "add two.txt" || c.Author != "Ada Lovelace" || c.When != 1700000100 || c.Empty || c.Conflict {
		t.Errorf("commit: %+v", c)
	}
	if st.Base != c1 || len(st.BaseBranches) != 1 || st.BaseBranches[0] != "feature" || st.More {
		t.Errorf("base: %s %v more=%v", st.Base, st.BaseBranches, st.More)
	}
	// A bookmark that only mirrors the forge is not news.
	if len(alice.Bookmarks) != 0 {
		t.Errorf("bookmarks: %+v", alice.Bookmarks)
	}
}

func TestWipShowsTheChangeBeingEdited(t *testing.T) {
	w := newWorld(t)
	alice := w.provision(aliceToken)
	c1 := w.change(w.base, "one.txt", changeA)
	// The working copy is a described change with content: that is work.
	w.show(alice.Repo, jjtest.View{Bookmarks: w.bookmarks(alice.Repo), Heads: []string{c1}, WorkingCopies: map[string]string{"default": c1, "second": c1}})
	w.svc.Tick()
	_, got := w.wip(aliceToken)
	c := got.Users[0].Stacks[0].Commits[0]
	if c.ID != c1 || strings.Join(c.WorkingCopy, ",") != "default,second" {
		t.Errorf("commit: %+v", c)
	}
	if got.Users[0].Stacks[0].BaseBranches[0] != "main" {
		t.Errorf("base branches: %v", got.Users[0].Stacks[0].BaseBranches)
	}
}

func TestWipBookmarkStates(t *testing.T) {
	w := newWorld(t)
	alice := w.provision(aliceToken)
	c1 := w.change(w.base, "one.txt", changeA)
	c2 := w.change(w.base, "two.txt", changeB)
	w.pushPast("ahead", c1)
	w.svc.Tick() // the import gives alice "ahead"
	marks := w.bookmarks(alice.Repo)
	marks["ahead"] = []string{w.base} // moved backwards: never pushed
	marks["torn"] = []string{c1, c2}  // conflicted
	w.forge.SetWriters(appRepo, "bob")
	w.forgetAnswers()
	marks["fresh"] = []string{c2} // new, and not pushed: alice has lost access
	w.show(alice.Repo, jjtest.View{Bookmarks: marks, Heads: []string{c1, c2}})
	w.svc.Tick()
	_, got := w.wip(bobToken)
	states := map[string]string{}
	for _, b := range got.Users[0].Bookmarks {
		states[b.Name] = b.State
	}
	want := map[string]string{"ahead": "differs", "torn": "conflicted", "fresh": "new"}
	if len(states) != len(want) {
		t.Fatalf("bookmarks: %+v", got.Users[0].Bookmarks)
	}
	for name, state := range want {
		if states[name] != state {
			t.Errorf("%s is %q, want %q", name, states[name], state)
		}
	}
}

func TestWipSaysWhenARepositoryIsSettling(t *testing.T) {
	w, alice, _, _, _ := inProgress(t)
	w.jj.Diverge(alice.Repo)
	_, got := w.wip(aliceToken)
	if !got.Users[0].Settling || len(got.Users[0].Stacks) != 0 {
		t.Errorf("%+v", got.Users[0])
	}
}

func TestWipRefusals(t *testing.T) {
	w, _, _, c2, _ := inProgress(t)
	for _, c := range []struct{ name, token, path string }{
		{"no token", "", "/jj/v1/repos/" + appRepo + "/wip"},
		{"a token the forge does not know", "tok-nobody", "/jj/v1/repos/" + appRepo + "/wip"},
		{"someone who may only read", carolToken, "/jj/v1/repos/" + appRepo + "/wip"},
		{"a repository nobody uses with jj", bobToken, "/jj/v1/repos/team/other/wip"},
		{"a repository that does not exist", aliceToken, "/jj/v1/repos/team/nope/wip"},
		{"a diff, no token", "", "/jj/v1/repos/" + appRepo + "/wip/" + c2},
		{"a diff, someone who may only read", carolToken, "/jj/v1/repos/" + appRepo + "/wip/" + c2},
		{"a diff, a repository nobody uses with jj", bobToken, "/jj/v1/repos/team/other/wip/" + c2},
		{"a diff of a commit that is not there", aliceToken, "/jj/v1/repos/" + appRepo + "/wip/" + strings.Repeat("1", 40)},
		{"a diff of something that is not a commit ID", aliceToken, "/jj/v1/repos/" + appRepo + "/wip/main"},
	} {
		a := w.call(http.MethodGet, c.token, c.path)
		if a.Code != http.StatusNotFound || a.Raw != `{"error":"not found"}` {
			t.Errorf("%s: %d %s", c.name, a.Code, a.Raw)
		}
	}
}

func TestWipDiffOverHTTP(t *testing.T) {
	w, _, c1, c2, _ := inProgress(t)
	a := w.call(http.MethodGet, bobToken, "/jj/v1/repos/"+appRepo+"/wip/"+c2)
	if a.Code != http.StatusOK {
		t.Fatalf("%d %s", a.Code, a.Raw)
	}
	var d wipDiff
	if err := json.Unmarshal([]byte(a.Raw), &d); err != nil {
		t.Fatal(err)
	}
	if d.ID != c2 || d.ChangeID != changeB || len(d.Parents) != 1 || d.Parents[0] != c1 {
		t.Errorf("commit: %+v", d)
	}
	if len(d.Files) != 1 || d.Files[0].Name != "two.txt" || d.Files[0].Status != "added" || !strings.Contains(d.Patch, "+two.txt") {
		t.Errorf("diff: %+v", d)
	}
}
