package companion

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// testRepo is a Git repository with a work tree, for building commits.
type testRepo struct {
	t   *testing.T
	dir string
}

func newTestRepo(t *testing.T) *testRepo {
	t.Helper()
	r := &testRepo{t: t, dir: t.TempDir()}
	r.run(nil, "init", "-q", "-b", "main")
	return r
}

func (r *testRepo) run(stdin []byte, args ...string) string {
	r.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = r.dir
	cmd.Stdin = bytes.NewReader(stdin)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Ada Lovelace", "GIT_AUTHOR_EMAIL=ada@example.org",
		"GIT_COMMITTER_NAME=Ada Lovelace", "GIT_COMMITTER_EMAIL=ada@example.org",
		"GIT_AUTHOR_DATE=1700000000 +0000", "GIT_COMMITTER_DATE=1700000000 +0000",
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (r *testRepo) write(name, content string) {
	r.t.Helper()
	p := filepath.Join(r.dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

func (r *testRepo) commit(msg string) string {
	r.t.Helper()
	r.run(nil, "add", "-A")
	r.run(nil, "commit", "-q", "--allow-empty", "--allow-empty-message", "-m", msg)
	return r.run(nil, "rev-parse", "HEAD")
}

func (r *testRepo) gitDir() string { return filepath.Join(r.dir, ".git") }

func fileNamed(d wipDiff, name string) *diffFile {
	for i := range d.Files {
		if d.Files[i].Name == name {
			return &d.Files[i]
		}
	}
	return nil
}

func TestDiffOf(t *testing.T) {
	r := newTestRepo(t)
	r.write("keep.txt", "one\ntwo\nthree\n")
	r.write("gone.txt", "bye\n")
	r.write("old name.txt", strings.Repeat("the same line\n", 20))
	root := r.commit("first")

	r.write("keep.txt", "one\n2\nthree\nfour\n")
	if err := os.Remove(filepath.Join(r.dir, "gone.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(r.dir, "old name.txt"), filepath.Join(r.dir, "new näme.txt")); err != nil {
		t.Fatal(err)
	}
	r.write("dir/added.go", "package x\n")
	r.write("blob.bin", "a\x00b\x00c")
	second := r.commit("second: a subject\n\nand a body")

	d, ok := diffOf(r.gitDir(), second)
	if !ok {
		t.Fatal("no diff for a commit that exists")
	}
	if d.Description != "second: a subject\n\nand a body" || d.Author != "Ada Lovelace" || d.Email != "ada@example.org" || d.When != 1700000000 {
		t.Errorf("commit fields: %+v", d)
	}
	if len(d.Parents) != 1 || d.Parents[0] != root {
		t.Errorf("parents = %v, want [%s]", d.Parents, root)
	}
	want := map[string]diffFile{
		"keep.txt":     {Status: "modified", Additions: 2, Deletions: 1},
		"gone.txt":     {Status: "deleted", Deletions: 1},
		"new näme.txt": {Status: "renamed", OldName: "old name.txt"},
		"dir/added.go": {Status: "added", Additions: 1},
		"blob.bin":     {Status: "added", Binary: true},
	}
	if len(d.Files) != len(want) {
		t.Fatalf("files = %+v", d.Files)
	}
	for name, w := range want {
		got := fileNamed(d, name)
		if got == nil {
			t.Errorf("%s: missing from %+v", name, d.Files)
			continue
		}
		w.Name = name
		if *got != w {
			t.Errorf("%s: got %+v, want %+v", name, *got, w)
		}
	}
	if d.Stats != (diffStats{Files: 5, Additions: 3, Deletions: 2}) {
		t.Errorf("stats = %+v", d.Stats)
	}
	for _, s := range []string{"diff --git a/keep.txt b/keep.txt", "+four", "-two", "+package x"} {
		if !strings.Contains(d.Patch, s) {
			t.Errorf("patch lacks %q", s)
		}
	}
	if d.Truncated {
		t.Error("a small patch is marked truncated")
	}
}

func TestDiffOfRootCommit(t *testing.T) {
	r := newTestRepo(t)
	r.write("a.txt", "x\ny\n")
	root := r.commit("first")
	d, ok := diffOf(r.gitDir(), root)
	if !ok {
		t.Fatal("no diff for the root commit")
	}
	if len(d.Parents) != 0 || len(d.Files) != 1 || d.Files[0].Status != "added" || d.Files[0].Additions != 2 {
		t.Errorf("root commit: %+v", d)
	}
}

func TestDiffOfEmptyChange(t *testing.T) {
	r := newTestRepo(t)
	r.write("a.txt", "x\n")
	r.commit("first")
	empty := r.commit("")
	d, ok := diffOf(r.gitDir(), empty)
	if !ok || len(d.Files) != 0 || d.Patch != "" || d.Description != "" {
		t.Errorf("empty change: ok=%v %+v", ok, d)
	}
}

// A commit made by jj carries its change ID in a header; the diff reports it,
// and a "change-id" line in the message is not mistaken for one.
func TestDiffOfChangeID(t *testing.T) {
	r := newTestRepo(t)
	r.write("a.txt", "x\n")
	root := r.commit("first")
	tree := r.run(nil, "rev-parse", root+"^{tree}")
	const id = "kkmpptxzrspxrzommnulwmwkkqwworpl"
	raw := "tree " + tree + "\nparent " + root + "\nauthor Ada Lovelace <ada@example.org> 1700000001 +0100\n" +
		"committer Ada Lovelace <ada@example.org> 1700000001 +0100\nchange-id " + id + "\n\nsubject\n\nchange-id zzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzz\n"
	c := r.run([]byte(raw), "hash-object", "-t", "commit", "-w", "--stdin")
	d, ok := diffOf(r.gitDir(), c)
	if !ok || d.ChangeID != id || d.When != 1700000001 {
		t.Errorf("ok=%v change id %q when %d", ok, d.ChangeID, d.When)
	}
}

func TestDiffOfTruncates(t *testing.T) {
	r := newTestRepo(t)
	r.write("a.txt", "x\n")
	r.commit("first")
	r.write("big.txt", strings.Repeat("0123456789abcdef0123456789abcdef\n", 50000))
	big := r.commit("big")
	d, ok := diffOf(r.gitDir(), big)
	if !ok || !d.Truncated || len(d.Patch) > patchLimit || !strings.HasSuffix(d.Patch, "\n") {
		t.Fatalf("ok=%v truncated=%v len=%d", ok, d.Truncated, len(d.Patch))
	}
	if d.Stats.Additions != 50000 {
		t.Errorf("stats cover %d lines, want all 50000", d.Stats.Additions)
	}
}

func TestDiffOfUnknown(t *testing.T) {
	r := newTestRepo(t)
	r.write("a.txt", "x\n")
	root := r.commit("first")
	tree := r.run(nil, "rev-parse", root+"^{tree}")
	for _, id := range []string{strings.Repeat("0", 40), "1234567890123456789012345678901234567890", tree} {
		if _, ok := diffOf(r.gitDir(), id); ok {
			t.Errorf("%s: a diff for something that is not a commit here", id)
		}
	}
}

func TestWipDiffPath(t *testing.T) {
	id := strings.Repeat("ab", 20)
	m := wipDiffPathRe.FindStringSubmatch("/jj/v1/repos/owner/repo/wip/" + id)
	if m == nil || m[1] != "owner/repo" || m[2] != id {
		t.Fatalf("match = %v", m)
	}
	for _, p := range []string{"/jj/v1/repos/owner/repo/wip", "/jj/v1/repos/owner/repo/wip/abc", "/jj/v1/repos/owner/repo/wip/" + id + "/x",
		"/jj/v1/repos/owner/repo/wip/" + strings.ToUpper(id), "/jj/v1/repos//wip/--upload-pack=x0000000000000000000000000000000"} {
		if wipDiffPathRe.MatchString(p) {
			t.Errorf("%s should not match", p)
		}
	}
}
