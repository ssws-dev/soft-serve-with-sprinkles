package git_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/charmbracelet/soft-serve/git"
)

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com",
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// TestResolveRefAndRead exercises ResolveRef plus the tree/blob/log read path
// the JSON API relies on, against a real temporary repository.
func TestResolveRefAndRead(t *testing.T) {
	dir := t.TempDir()
	runGit(t, dir, "init", "-b", "main")
	mustWrite(t, filepath.Join(dir, "hello.txt"), "hi\n")
	if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(dir, "sub", "nested.txt"), "deep\n")
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-m", "initial commit")

	repo, err := git.Open(dir)
	if err != nil {
		t.Fatalf("open: %v", err)
	}

	head, err := repo.ResolveRef("")
	if err != nil {
		t.Fatalf("resolve HEAD: %v", err)
	}
	byName, err := repo.ResolveRef("main")
	if err != nil {
		t.Fatalf("resolve main: %v", err)
	}
	if head.ID != byName.ID {
		t.Fatalf("HEAD %s != main %s", head.ID, byName.ID)
	}
	bySHA, err := repo.ResolveRef(head.ID)
	if err != nil {
		t.Fatalf("resolve by sha: %v", err)
	}
	if bySHA.ID != head.ID {
		t.Fatalf("sha resolve mismatch: %s != %s", bySHA.ID, head.ID)
	}

	tree, err := repo.TreePath(head, "")
	if err != nil {
		t.Fatalf("tree: %v", err)
	}
	entries, err := tree.Entries()
	if err != nil {
		t.Fatalf("entries: %v", err)
	}
	names := map[string]bool{}
	for _, e := range entries {
		names[e.Name()] = true
	}
	if !names["hello.txt"] || !names["sub"] {
		t.Fatalf("missing entries, got %v", names)
	}

	entry, err := tree.TreeEntry("sub/nested.txt")
	if err != nil {
		t.Fatalf("tree entry: %v", err)
	}
	content, err := entry.Contents()
	if err != nil {
		t.Fatalf("contents: %v", err)
	}
	if string(content) != "deep\n" {
		t.Fatalf("content = %q, want %q", string(content), "deep\n")
	}

	commits, err := repo.CommitsByPage(head, 1, 10)
	if err != nil {
		t.Fatalf("log: %v", err)
	}
	if len(commits) != 1 {
		t.Fatalf("commits = %d, want 1", len(commits))
	}
	if got := commits[0].Summary(); got != "initial commit" {
		t.Fatalf("summary = %q, want %q", got, "initial commit")
	}
}

func mustWrite(t *testing.T, p, content string) {
	t.Helper()
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
