package git_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/charmbracelet/soft-serve/git"
)

// runGitAt runs git with a fixed author/committer date so creatordate
// ordering between tags is deterministic.
func runGitAt(t *testing.T, dir, date string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com",
		"GIT_AUTHOR_DATE="+date, "GIT_COMMITTER_DATE="+date,
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func TestReleaseTags(t *testing.T) {
	dir := t.TempDir()
	runGitAt(t, dir, "2026-01-01T10:00:00Z", "init", "-b", "main")
	mustWrite(t, filepath.Join(dir, "a.txt"), "one\n")
	runGitAt(t, dir, "2026-01-01T10:00:00Z", "add", ".")
	runGitAt(t, dir, "2026-01-01T10:00:00Z", "commit", "-m", "first")
	runGitAt(t, dir, "2026-01-01T10:00:00Z", "tag", "v0.1.0") // lightweight

	mustWrite(t, filepath.Join(dir, "b.txt"), "two\n")
	runGitAt(t, dir, "2026-02-01T10:00:00Z", "add", ".")
	runGitAt(t, dir, "2026-02-01T10:00:00Z", "commit", "-m", "second")
	runGitAt(t, dir, "2026-02-01T10:00:00Z", "tag", "-a", "v1.0.0", "-m", "Release 1.0\n\nWith some notes.")

	repo, err := git.Open(dir)
	if err != nil {
		t.Fatalf("open: %v", err)
	}

	tags, total, err := repo.ReleaseTags(1, 30)
	if err != nil {
		t.Fatal(err)
	}
	if total != 2 || len(tags) != 2 {
		t.Fatalf("got %d tags (total %d), want 2", len(tags), total)
	}

	newest, oldest := tags[0], tags[1]
	if newest.Name != "v1.0.0" || oldest.Name != "v0.1.0" {
		t.Fatalf("order = %s, %s; want v1.0.0 newest first", newest.Name, oldest.Name)
	}

	if !newest.Annotated {
		t.Error("v1.0.0 should be annotated")
	}
	if newest.Message != "Release 1.0\n\nWith some notes." {
		t.Errorf("message = %q", newest.Message)
	}
	if newest.Tagger == nil || newest.Tagger.Name != "Test" {
		t.Errorf("tagger = %+v, want Test", newest.Tagger)
	}
	if newest.When.IsZero() {
		t.Error("annotated tag date is zero")
	}

	if oldest.Annotated {
		t.Error("v0.1.0 should be lightweight")
	}
	if oldest.Message != "" {
		t.Errorf("lightweight message = %q, want empty", oldest.Message)
	}
	if oldest.Tagger == nil || oldest.Tagger.Name != "Test" {
		t.Errorf("lightweight fallback tagger = %+v, want commit author", oldest.Tagger)
	}
	if oldest.When.IsZero() {
		t.Error("lightweight tag date is zero")
	}
	if newest.TargetSHA == oldest.TargetSHA {
		t.Error("tags should target different commits")
	}
	if !newest.When.After(oldest.When) {
		t.Errorf("newest.When %v should be after oldest.When %v", newest.When, oldest.When)
	}

	// Pagination: one per page, second page holds the older tag.
	pageTwo, total, err := repo.ReleaseTags(2, 1)
	if err != nil {
		t.Fatal(err)
	}
	if total != 2 || len(pageTwo) != 1 || pageTwo[0].Name != "v0.1.0" {
		t.Fatalf("page 2 = %+v (total %d), want [v0.1.0] 2", pageTwo, total)
	}

	// Past the end: empty page, correct total.
	empty, total, err := repo.ReleaseTags(5, 30)
	if err != nil {
		t.Fatal(err)
	}
	if total != 2 || len(empty) != 0 {
		t.Fatalf("page 5 = %d items (total %d), want 0 items", len(empty), total)
	}
}

func TestReleaseTagsNoTags(t *testing.T) {
	dir := t.TempDir()
	runGitAt(t, dir, "2026-01-01T10:00:00Z", "init", "-b", "main")
	mustWrite(t, filepath.Join(dir, "a.txt"), "one\n")
	runGitAt(t, dir, "2026-01-01T10:00:00Z", "add", ".")
	runGitAt(t, dir, "2026-01-01T10:00:00Z", "commit", "-m", "first")

	repo, err := git.Open(dir)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	tags, total, err := repo.ReleaseTags(1, 30)
	if err != nil {
		t.Fatal(err)
	}
	if total != 0 || len(tags) != 0 {
		t.Fatalf("got %d tags (total %d), want none", len(tags), total)
	}
}
