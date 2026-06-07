package git_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/charmbracelet/soft-serve/git"
)

func TestAllFiles(t *testing.T) {
	dir := t.TempDir()
	runGit(t, dir, "init", "-b", "main")
	mustWrite(t, filepath.Join(dir, "README.md"), "hi\n")
	if err := os.MkdirAll(filepath.Join(dir, "a", "b"), 0o755); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(dir, "a", "b", "deep.go"), "package b\n")
	mustWrite(t, filepath.Join(dir, "a", "shallow.txt"), "x\n")
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-m", "init")

	repo, err := git.Open(dir)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	head, err := repo.ResolveRef("")
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	files, err := repo.AllFiles(head)
	if err != nil {
		t.Fatalf("all files: %v", err)
	}

	got := map[string]bool{}
	for _, f := range files {
		got[f] = true
	}
	for _, want := range []string{"README.md", "a/b/deep.go", "a/shallow.txt"} {
		if !got[want] {
			t.Errorf("AllFiles missing %q; got %v", want, files)
		}
	}
	if len(files) != 3 {
		t.Errorf("AllFiles len = %d, want 3: %v", len(files), files)
	}
}
