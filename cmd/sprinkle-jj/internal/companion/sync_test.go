package companion

import (
	"testing"

	"ssws.dev/soft/cmd/sprinkle-jj/internal/jjtest"
	"ssws.dev/soft/cmd/sprinkle-jj/internal/pb"
)

// change makes a jj commit on top of parent that adds a file, and returns it.
func (w *world) change(parent, file, changeID string) string {
	w.t.Helper()
	w.work.Checkout(parent)
	w.work.Write(file, file+"\n")
	return w.work.JJCommit("add "+file+"\n", changeID)
}

// move sets one bookmark in a user's jj repository, keeping the others, as a
// jj command of theirs would.
func (w *world) move(jjRepo, name, commit string) {
	marks := w.bookmarks(jjRepo)
	marks[name] = []string{commit}
	w.show(jjRepo, jjtest.View{Bookmarks: marks, Heads: []string{commit}})
}

func (w *world) wantBranch(name, commit, why string) {
	w.t.Helper()
	if got := w.forge.Branch(appRepo, name); got != commit {
		w.t.Errorf("%s: the forge has %s at %.8s, want %.8s", why, name, got, commit)
	}
}

func TestSyncPushesANewBookmarkAsItsUser(t *testing.T) {
	w := newWorld(t)
	alice := w.provision(aliceToken)
	c1 := w.change(w.base, "one.txt", changeA)
	w.move(alice.Repo, "feature", c1)

	w.svc.Tick()
	w.wantBranch("feature", c1, "a new bookmark")
	w.wantBranch("main", w.base, "a bookmark nobody moved")
	// Pushed with alice's token, so the forge saw alice. The service's own
	// token may not push at all.
	pushes := w.forge.Pushes()
	if len(pushes) != 1 || pushes[0] != (jjtest.Push{User: "alice", Repo: appRepo}) {
		t.Errorf("pushes = %v, want one by alice", pushes)
	}
	// The forge's copy is the same commit, change ID and all.
	raw, err := w.forge.Git(appRepo, "cat-file", "commit", c1)
	if err != nil || raw != w.work.Run(nil, "cat-file", "commit", c1) {
		t.Errorf("the pushed commit differs: %v\n%s", err, raw)
	}

	// Nothing more happens while nothing changes.
	w.svc.Tick()
	w.svc.Tick()
	if got := len(w.forge.Pushes()); got != 1 {
		t.Errorf("%d pushes after idle rounds, want 1", got)
	}
}

func TestSyncFollowsAFastForward(t *testing.T) {
	w := newWorld(t)
	alice := w.provision(aliceToken)
	c1 := w.change(w.base, "one.txt", changeA)
	w.move(alice.Repo, "main", c1)
	w.svc.Tick()
	w.wantBranch("main", c1, "main moved forward")
	c2 := w.change(c1, "two.txt", changeB)
	w.move(alice.Repo, "main", c2)
	w.svc.Tick()
	w.wantBranch("main", c2, "main moved forward again")
}

func TestSyncDoesNotRewindTheForge(t *testing.T) {
	w := newWorld(t)
	alice := w.provision(aliceToken)
	c1 := w.change(w.base, "one.txt", changeA)
	w.pushPast("main", c1) // someone pushed with Git
	w.svc.Tick()           // the import brings it to alice
	if got := w.bookmarks(alice.Repo)["main"]; len(got) != 1 || got[0] != c1 {
		t.Fatalf("after the import alice has main at %v", got)
	}
	// Alice puts her bookmark back where it was: behind the forge.
	w.move(alice.Repo, "main", w.base)
	w.svc.Tick()
	w.wantBranch("main", c1, "a bookmark moved backwards")
	if got := len(w.forge.Pushes()); got != 0 {
		t.Errorf("%d pushes, want none", got)
	}
}

func TestSyncRewritesABranchNobodyElseMoved(t *testing.T) {
	w := newWorld(t)
	alice := w.provision(aliceToken)
	c1 := w.change(w.base, "one.txt", changeA)
	w.move(alice.Repo, "feature", c1)
	w.svc.Tick()
	w.svc.Tick() // the import records that alice and the forge agree
	w.wantBranch("feature", c1, "the first push")

	// Alice rewords the change: same parent, a different commit.
	c1b := w.change(w.base, "one-reworded.txt", changeA)
	w.move(alice.Repo, "feature", c1b)
	w.svc.Tick()
	w.wantBranch("feature", c1b, "a rewrite of a branch only alice moved")
}

func TestSyncDoesNotOverwriteSomeoneElsesMove(t *testing.T) {
	w := newWorld(t)
	alice := w.provision(aliceToken)
	c1 := w.change(w.base, "one.txt", changeA)
	w.move(alice.Repo, "feature", c1)
	w.svc.Tick()
	w.svc.Tick()

	// In the same few seconds, somebody pushes the branch somewhere else
	// with Git and alice rewrites her change.
	theirs := w.change(w.base, "theirs.txt", changeB)
	w.pushPast("feature", theirs)
	mine := w.change(w.base, "mine.txt", changeC)
	w.move(alice.Repo, "feature", mine)
	before := len(w.forge.Pushes())
	w.svc.Tick()
	w.wantBranch("feature", theirs, "a branch that moved on both sides")
	if got := len(w.forge.Pushes()) - before; got != 0 {
		t.Errorf("%d pushes, want none", got)
	}
}

func TestSyncDoesNotBringBackADeletedBranch(t *testing.T) {
	w := newWorld(t)
	alice := w.provision(aliceToken)
	bob := w.provision(bobToken)
	c1 := w.change(w.base, "one.txt", changeA)
	w.move(alice.Repo, "feature", c1)
	w.svc.Tick()
	w.svc.Tick() // bob's repository gets the branch as a bookmark
	if got := w.bookmarks(bob.Repo)["feature"]; len(got) != 1 || got[0] != c1 {
		t.Fatalf("bob has feature at %v", got)
	}

	// The branch is deleted on the forge. Both still have the bookmark.
	if out, err := w.forge.Git(appRepo, "update-ref", "-d", "refs/heads/feature"); err != nil {
		t.Fatal(out)
	}
	w.svc.Tick()
	// Each of them runs another jj command, about something else.
	c2 := w.change(w.base, "two.txt", changeB)
	w.move(alice.Repo, "other", c2)
	c3 := w.change(w.base, "three.txt", changeC)
	w.move(bob.Repo, "bobs", c3)
	w.svc.Tick()
	w.svc.Tick()
	w.wantBranch("feature", "", "a branch deleted on the forge")
	w.wantBranch("other", c2, "alice's new bookmark")
	w.wantBranch("bobs", c3, "bob's new bookmark")
}

func TestSyncImportsWhatGitPushed(t *testing.T) {
	w := newWorld(t)
	alice := w.provision(aliceToken)
	bob := w.provision(bobToken)
	a0, b0 := w.importsInto(alice.Repo), w.importsInto(bob.Repo)
	w.svc.Tick()
	w.svc.Tick()
	if w.importsInto(alice.Repo) != a0 || w.importsInto(bob.Repo) != b0 {
		t.Errorf("imports with nothing new on the forge")
	}
	c1 := w.change(w.base, "one.txt", changeA)
	w.pushPast("main", c1)
	w.svc.Tick()
	w.svc.Tick()
	// Once into each user's repository, however many rounds follow.
	if a, b := w.importsInto(alice.Repo)-a0, w.importsInto(bob.Repo)-b0; a != 1 || b != 1 {
		t.Errorf("imports after one push: alice %d, bob %d, want 1 each", a, b)
	}
	for _, r := range []string{alice.Repo, bob.Repo} {
		if got := w.bookmarks(r)["main"]; len(got) != 1 || got[0] != c1 {
			t.Errorf("main is at %v in %s", got, r)
		}
	}
	if got := len(w.forge.Pushes()); got != 0 {
		t.Errorf("an import caused %d pushes", got)
	}
}

// After a restart the companion has nobody's token. A bookmark moved then
// waits, and goes out as soon as its user's client calls again.
func TestSyncWaitsForTheUsersTokenAfterARestart(t *testing.T) {
	w := newWorld(t)
	alice := w.provision(aliceToken)
	w.start()
	c1 := w.change(w.base, "one.txt", changeA)
	w.move(alice.Repo, "feature", c1)
	for range 5 {
		w.svc.Tick()
	}
	w.wantBranch("feature", "", "a bookmark moved while the companion has no token of its user's")

	if _, err := pb.NewOpStoreServiceClient(w.conn()).GetOpHeads(as(aliceToken), &pb.GetOpHeadsRequest{RepoId: alice.Repo}); err != nil {
		t.Fatal(err)
	}
	w.svc.Tick()
	w.wantBranch("feature", c1, "the same bookmark after alice's client called")
	if p := w.forge.Pushes(); len(p) != 1 || p[0].User != "alice" {
		t.Errorf("pushes = %v", p)
	}
}

// Someone who can no longer push on the forge has nothing pushed for them.
func TestSyncStopsForAUserWhoLostAccess(t *testing.T) {
	w := newWorld(t)
	alice := w.provision(aliceToken)
	w.forge.SetWriters(appRepo, "bob")
	w.forgetAnswers()
	c1 := w.change(w.base, "one.txt", changeA)
	w.move(alice.Repo, "feature", c1)
	w.svc.Tick()
	w.svc.Tick()
	w.wantBranch("feature", "", "a bookmark of a user who lost push access")
	if got := len(w.forge.Pushes()); got != 0 {
		t.Errorf("%d pushes, want none", got)
	}
	// Not even tried: the companion asks the forge first.
	if got := w.forge.RefusedPushes(); len(got) != 0 {
		t.Errorf("pushes tried and refused: %v", got)
	}
}

func TestSyncSkipsWhatIsNotABranch(t *testing.T) {
	w := newWorld(t)
	alice := w.provision(aliceToken)
	c1 := w.change(w.base, "one.txt", changeA)
	c2 := w.change(w.base, "two.txt", changeB)
	c3 := w.change(w.base, "three.txt", changeC)
	marks := w.bookmarks(alice.Repo)
	marks["good"] = []string{c1}
	marks["bad..name"] = []string{c2} // not a Git branch name
	marks["torn"] = []string{c2, c3}  // conflicted
	w.jj.MarkSigned(c3)
	marks["signed"] = []string{c3} // on a commit the bridge does not write
	w.show(alice.Repo, jjtest.View{Bookmarks: marks, Heads: []string{c1, c2, c3}})
	w.svc.Tick()
	w.wantBranch("good", c1, "the one ordinary bookmark")
	branches, _ := w.forge.Git(appRepo, "for-each-ref", "--format=%(refname:short)", "refs/heads")
	if branches != "good\nmain" {
		t.Errorf("the forge's branches are %q, want good and main", branches)
	}
}

// Two of a user's commands overlapped: the repository has two operation
// heads until their next command. Nothing is pushed from that state.
func TestSyncWaitsWhileARepositoryIsSettling(t *testing.T) {
	w := newWorld(t)
	alice := w.provision(aliceToken)
	c1 := w.change(w.base, "one.txt", changeA)
	w.move(alice.Repo, "feature", c1)
	w.jj.Diverge(alice.Repo)
	w.svc.Tick()
	w.wantBranch("feature", "", "a bookmark in a repository with two operation heads")
	w.move(alice.Repo, "feature", c1) // her next command settles it
	w.svc.Tick()
	w.wantBranch("feature", c1, "the same bookmark once settled")
}
