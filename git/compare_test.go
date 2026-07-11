package git_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/soft-serve/git"
)

// compareFixture builds:
//
//	A --- B          (main)
//	 \
//	  C --- D        (feature)
//
// and returns the opened repo. Divergent on both sides so three-dot
// semantics are observable: comparing main→feature must not include B's
// changes in the diff.
func compareFixture(t *testing.T) (*git.Repository, string) {
	t.Helper()
	dir := t.TempDir()
	runGitAt(t, dir, "2026-01-01T10:00:00Z", "init", "-b", "main")
	mustWrite(t, filepath.Join(dir, "shared.txt"), "base\n")
	runGitAt(t, dir, "2026-01-01T10:00:00Z", "add", ".")
	runGitAt(t, dir, "2026-01-01T10:00:00Z", "commit", "-m", "A: base")

	runGitAt(t, dir, "2026-01-02T10:00:00Z", "checkout", "-q", "-b", "feature")
	mustWrite(t, filepath.Join(dir, "feature1.txt"), "one\n")
	runGitAt(t, dir, "2026-01-02T10:00:00Z", "add", ".")
	runGitAt(t, dir, "2026-01-02T10:00:00Z", "commit", "-m", "C: feature one")
	mustWrite(t, filepath.Join(dir, "feature2.txt"), "two\n")
	runGitAt(t, dir, "2026-01-03T10:00:00Z", "add", ".")
	runGitAt(t, dir, "2026-01-03T10:00:00Z", "commit", "-m", "D: feature two")

	runGitAt(t, dir, "2026-01-04T10:00:00Z", "checkout", "-q", "main")
	mustWrite(t, filepath.Join(dir, "main-only.txt"), "main\n")
	runGitAt(t, dir, "2026-01-04T10:00:00Z", "add", ".")
	runGitAt(t, dir, "2026-01-04T10:00:00Z", "commit", "-m", "B: main only")

	repo, err := git.Open(dir)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	return repo, dir
}

func resolveSHA(t *testing.T, repo *git.Repository, rev string) string {
	t.Helper()
	ref, err := repo.ResolveRef(rev)
	if err != nil {
		t.Fatalf("resolve %s: %v", rev, err)
	}
	return ref.ID
}

func TestCompareDivergentBranches(t *testing.T) {
	repo, _ := compareFixture(t)
	main := resolveSHA(t, repo, "main")
	feature := resolveSHA(t, repo, "feature")

	cmp, err := repo.Compare(main, feature)
	if err != nil {
		t.Fatal(err)
	}

	if cmp.TotalCommits != 2 || len(cmp.Commits) != 2 {
		t.Fatalf("commits = %d (total %d), want 2", len(cmp.Commits), cmp.TotalCommits)
	}
	// newest first, like git log
	if got := cmp.Commits[0].Summary(); got != "D: feature two" {
		t.Errorf("newest commit = %q", got)
	}
	if got := cmp.Commits[1].Summary(); got != "C: feature one" {
		t.Errorf("oldest commit = %q", got)
	}

	// merge base is A — resolve it independently as feature's grandparent
	if base := resolveSHA(t, repo, "feature~2"); cmp.MergeBase != base {
		t.Errorf("mergeBase = %s, want %s (commit A)", cmp.MergeBase, base)
	}

	// three-dot: feature's files appear, main's own change must NOT
	names := make([]string, 0, len(cmp.Diff.Files))
	for _, f := range cmp.Diff.Files {
		names = append(names, f.Name)
	}
	joined := strings.Join(names, ",")
	if !strings.Contains(joined, "feature1.txt") || !strings.Contains(joined, "feature2.txt") {
		t.Errorf("diff files = %v, want the two feature files", names)
	}
	if strings.Contains(joined, "main-only.txt") {
		t.Errorf("diff includes main-only.txt — two-dot semantics leaked in: %v", names)
	}
	if cmp.Diff.IsIncomplete() {
		t.Error("small diff reported as truncated")
	}
}

func TestCompareSameRev(t *testing.T) {
	repo, _ := compareFixture(t)
	main := resolveSHA(t, repo, "main")

	cmp, err := repo.Compare(main, main)
	if err != nil {
		t.Fatal(err)
	}
	if cmp.TotalCommits != 0 || len(cmp.Commits) != 0 || len(cmp.Diff.Files) != 0 {
		t.Errorf("self-compare: commits=%d total=%d diffFiles=%d, want all zero",
			len(cmp.Commits), cmp.TotalCommits, len(cmp.Diff.Files))
	}
}

func TestCompareReverseDirection(t *testing.T) {
	repo, _ := compareFixture(t)
	main := resolveSHA(t, repo, "main")
	feature := resolveSHA(t, repo, "feature")

	// feature→main: only B is between; diff shows main-only.txt
	cmp, err := repo.Compare(feature, main)
	if err != nil {
		t.Fatal(err)
	}
	if cmp.TotalCommits != 1 || len(cmp.Commits) != 1 {
		t.Fatalf("commits = %d (total %d), want 1", len(cmp.Commits), cmp.TotalCommits)
	}
	if got := cmp.Commits[0].Summary(); got != "B: main only" {
		t.Errorf("commit = %q", got)
	}
	if len(cmp.Diff.Files) != 1 || cmp.Diff.Files[0].Name != "main-only.txt" {
		t.Errorf("diff files = %+v, want only main-only.txt", cmp.Diff.Files)
	}
}

func TestCompareCommitTruncation(t *testing.T) {
	repo, _ := compareFixture(t)
	main := resolveSHA(t, repo, "main")
	feature := resolveSHA(t, repo, "feature")

	old := git.CompareMaxCommits
	git.CompareMaxCommits = 1
	defer func() { git.CompareMaxCommits = old }()

	cmp, err := repo.Compare(main, feature)
	if err != nil {
		t.Fatal(err)
	}
	if cmp.TotalCommits != 2 || len(cmp.Commits) != 1 {
		t.Errorf("commits = %d, total = %d; want 1 of 2 (truncated)",
			len(cmp.Commits), cmp.TotalCommits)
	}
}
