package bridge_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	"ssws.dev/soft/cmd/sprinkle-jj/internal/bridge"
	"ssws.dev/soft/cmd/sprinkle-jj/internal/jjtest"
	"ssws.dev/soft/cmd/sprinkle-jj/internal/pb"
)

const (
	changeA = "kkmpptxzrspxrzommnulwmwkkqwworpl"
	changeB = "zzzzyyyyxxxxwwwwvvvvuuuuttttssss"
)

// fixture is a source repository behind a fake jj-server, and an empty Git
// repository for the bridge to write into.
type fixture struct {
	src    *jjtest.Repo
	server *jjtest.Server
	target string
	bridge *bridge.Bridge
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{src: jjtest.NewRepo(t), target: filepath.Join(t.TempDir(), "target.git")}
	f.server = jjtest.StartServer(t, f.src.GitDir())
	if out, err := exec.Command("git", "init", "-q", "--bare", f.target).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	conn, err := grpc.NewClient(strings.TrimPrefix(f.server.URL, "http://"), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() }) //nolint:errcheck
	f.bridge = bridge.New(context.Background(), pb.NewBackendServiceClient(conn), pb.NewOpStoreServiceClient(conn), "project", f.target)
	return f
}

func (f *fixture) git(t *testing.T, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"--git-dir", f.target}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// history builds a Git commit and two jj commits over a tree with the kinds
// of entry Git has, and returns the three commits, oldest first.
func history(t *testing.T, r *jjtest.Repo) (base, one, two string) {
	t.Helper()
	r.Write("README.md", "hello\n")
	r.Write("a.txt", "sorts before the directory a\n")
	r.Write("a/inner.txt", "in a directory\n")
	r.Write("bin/tool", "#!/bin/sh\n")
	if err := os.Chmod(filepath.Join(r.Dir, "bin/tool"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("README.md", filepath.Join(r.Dir, "link")); err != nil {
		t.Fatal(err)
	}
	r.Write("big.bin", strings.Repeat("0123456789", 700)) // several chunks
	base = r.Commit("a plain Git commit\n\nwith a body")
	r.Write("README.md", "hello, jj\n")
	one = r.JJCommit("first jj change\n", changeA)
	r.Write("a/deeper/new.txt", "x\n")
	two = r.JJCommit("second jj change\n\nits body\n", changeB)
	return base, one, two
}

func TestSyncWritesTheSameObjects(t *testing.T) {
	f := newFixture(t)
	base, one, two := history(t, f.src)
	f.server.SetView("repo", jjtest.View{
		Bookmarks: map[string][]string{"main": {base}, "feature": {two}},
		Heads:     []string{two},
	})
	v, err := f.bridge.Sync("repo")
	if err != nil {
		t.Fatal(err)
	}
	if v.Bookmarks["main"] != base || v.Bookmarks["feature"] != two || len(v.Bookmarks) != 2 {
		t.Errorf("bookmarks = %v", v.Bookmarks)
	}
	if len(v.Heads) != 1 || v.Heads[0] != two || len(v.Notes) != 0 {
		t.Errorf("heads = %v, notes = %v", v.Heads, v.Notes)
	}
	// Every commit landed under its own ID, byte for byte: the plain Git
	// one from its raw object, the jj ones rebuilt from their fields.
	for _, id := range []string{base, one, two} {
		want := f.src.Run(nil, "cat-file", "commit", id)
		if got := f.git(t, "cat-file", "commit", id); got != want {
			t.Errorf("commit %s differs:\n got %q\nwant %q", id[:8], got, want)
		}
	}
	// The whole history is there and sound, with nothing missing.
	f.git(t, "update-ref", "refs/heads/check", two)
	if out := f.git(t, "fsck", "--strict", "--no-dangling"); strings.Contains(out, "error") || strings.Contains(out, "missing") {
		t.Errorf("fsck: %s", out)
	}
	if got, want := f.git(t, "ls-tree", "-r", two), f.src.Run(nil, "ls-tree", "-r", two); got != want {
		t.Errorf("tree differs:\n got %s\nwant %s", got, want)
	}
	if f.bridge.Stats.Commits != 3 {
		t.Errorf("wrote %d commits, want 3", f.bridge.Stats.Commits)
	}
}

func TestSyncIsIncremental(t *testing.T) {
	f := newFixture(t)
	base, _, two := history(t, f.src)
	f.server.SetView("repo", jjtest.View{Bookmarks: map[string][]string{"main": {base}}})
	if _, err := f.bridge.Sync("repo"); err != nil {
		t.Fatal(err)
	}
	first := f.bridge.Stats
	if first.Commits != 1 {
		t.Fatalf("first sync wrote %d commits, want 1", first.Commits)
	}
	f.server.SetView("repo", jjtest.View{Bookmarks: map[string][]string{"main": {base}}, Heads: []string{two}})
	if _, err := f.bridge.Sync("repo"); err != nil {
		t.Fatal(err)
	}
	// Only the two new commits, and only the trees and file that changed.
	if got := f.bridge.Stats.Commits - first.Commits; got != 2 {
		t.Errorf("second sync wrote %d commits, want 2", got)
	}
	if got := f.bridge.Stats.Blobs - first.Blobs; got != 2 {
		t.Errorf("second sync wrote %d files, want 2 (README.md and new.txt)", got)
	}
	before := f.bridge.Stats
	if _, err := f.bridge.Sync("repo"); err != nil {
		t.Fatal(err)
	}
	if f.bridge.Stats != before {
		t.Errorf("a sync with nothing new wrote something: %+v then %+v", before, f.bridge.Stats)
	}
}

func TestSyncReadsATreeInPages(t *testing.T) {
	f := newFixture(t)
	_, _, two := history(t, f.src)
	f.server.TreePage = 2
	f.server.SetView("repo", jjtest.View{Heads: []string{two}})
	v, err := f.bridge.Sync("repo")
	if err != nil || len(v.Notes) != 0 {
		t.Fatalf("err = %v, notes = %v", err, v.Notes)
	}
	if got, want := f.git(t, "ls-tree", "-r", two), f.src.Run(nil, "ls-tree", "-r", two); got != want {
		t.Errorf("tree differs:\n got %s\nwant %s", got, want)
	}
}

func TestSyncLeavesAloneWhatItCannotWrite(t *testing.T) {
	f := newFixture(t)
	base, one, two := history(t, f.src)
	f.server.MarkConflicted(two)
	f.server.MarkSigned(one)
	f.server.SetView("repo", jjtest.View{
		Bookmarks: map[string][]string{
			"main":   {base},
			"signed": {one},
			"both":   {base, one}, // moved in two places: conflicted
		},
		Heads: []string{two, strings.Repeat("0", 40)},
	})
	v, err := f.bridge.Sync("repo")
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Bookmarks) != 1 || v.Bookmarks["main"] != base {
		t.Errorf("bookmarks = %v, want only main", v.Bookmarks)
	}
	if len(v.Heads) != 0 {
		t.Errorf("heads = %v, want none: the only real head is behind a signed commit", v.Heads)
	}
	notes := strings.Join(v.Notes, "\n")
	for _, want := range []string{"bookmark both is conflicted", "bookmark signed", "signed", "head "} {
		if !strings.Contains(notes, want) {
			t.Errorf("notes lack %q:\n%s", want, notes)
		}
	}
	// Neither commit was written.
	for _, id := range []string{one, two} {
		if err := exec.Command("git", "--git-dir", f.target, "cat-file", "-e", id).Run(); err == nil {
			t.Errorf("commit %s was written", id[:8])
		}
	}
}

func TestConflictedCommitIsNotWritten(t *testing.T) {
	f := newFixture(t)
	base, one, _ := history(t, f.src)
	f.server.MarkConflicted(one)
	f.server.SetView("repo", jjtest.View{Bookmarks: map[string][]string{"main": {base}}, Heads: []string{one}})
	v, err := f.bridge.Sync("repo")
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Heads) != 0 || !strings.Contains(strings.Join(v.Notes, "\n"), "conflicted") {
		t.Errorf("heads = %v, notes = %v", v.Heads, v.Notes)
	}
	if f.bridge.Stats.Skipped != 1 {
		t.Errorf("skipped = %d, want 1", f.bridge.Stats.Skipped)
	}
}

func TestSeveralOperationHeads(t *testing.T) {
	f := newFixture(t)
	base, _, _ := history(t, f.src)
	f.server.SetView("repo", jjtest.View{Bookmarks: map[string][]string{"main": {base}}})
	op, err := f.bridge.OpHead("repo")
	if err != nil || len(op) != 32 {
		t.Fatalf("op head %q, err %v", op, err)
	}
	f.server.Diverge("repo")
	if _, err := f.bridge.OpHead("repo"); !errors.Is(err, bridge.ErrDivergent) {
		t.Errorf("OpHead: %v, want ErrDivergent", err)
	}
	if _, err := f.bridge.Sync("repo"); !errors.Is(err, bridge.ErrDivergent) {
		t.Errorf("Sync: %v, want ErrDivergent", err)
	}
}

func TestOpHeadChangesWithTheView(t *testing.T) {
	f := newFixture(t)
	base, one, _ := history(t, f.src)
	f.server.SetView("repo", jjtest.View{Bookmarks: map[string][]string{"main": {base}}})
	a, _ := f.bridge.OpHead("repo")
	b, _ := f.bridge.OpHead("repo")
	f.server.SetView("repo", jjtest.View{Bookmarks: map[string][]string{"main": {one}}})
	c, _ := f.bridge.OpHead("repo")
	if a != b || a == c {
		t.Errorf("op heads %s %s %s: want the first two equal and the third new", a, b, c)
	}
}

func TestChangeID(t *testing.T) {
	// jj writes hex digits 0..f as z..k.
	got := bridge.ChangeID([]byte{0x01, 0x23, 0x45, 0x67, 0x89, 0xab, 0xcd, 0xef})
	if got != "zyxwvutsrqponmlk" {
		t.Errorf("ChangeID = %s", got)
	}
}
