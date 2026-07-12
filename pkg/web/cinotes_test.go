package web

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	garepo "github.com/google/git-appraise/repository"
	"github.com/google/git-appraise/review/ci"
)

func ciNoteFixture(t *testing.T) (string, string) {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) {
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
	run("init", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", ".")
	run("commit", "-m", "base")
	out, err := exec.Command("git", "-C", dir, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	return dir, strings.TrimSpace(string(out))
}

func TestMirrorCINote(t *testing.T) {
	dir, sha := ciNoteFixture(t)

	// Simulate the production server: an OS user with no git identity
	// configured anywhere. The mirror must pin its own committer identity
	// (this is exactly what broke on the first deploy).
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")
	t.Setenv("GIT_AUTHOR_NAME", "")
	t.Setenv("GIT_AUTHOR_EMAIL", "")
	t.Setenv("GIT_COMMITTER_NAME", "")
	t.Setenv("GIT_COMMITTER_EMAIL", "")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("EMAIL", "")

	if err := mirrorCINote(dir, sha, "sprinkle-runner", "success", "http://ci/runs/1"); err != nil {
		t.Fatal(err)
	}
	// "error" statuses map to git-appraise's failure
	if err := mirrorCINote(dir, sha, "deploy", "error", ""); err != nil {
		t.Fatal(err)
	}

	repo, err := garepo.NewGitRepo(dir)
	if err != nil {
		t.Fatal(err)
	}
	reports := ci.ParseAllValid(repo.GetNotes(ci.Ref, sha))
	if len(reports) != 2 {
		t.Fatalf("got %d reports, want 2", len(reports))
	}
	byAgent := map[string]ci.Report{}
	for _, r := range reports {
		byAgent[r.Agent] = r
	}
	if r := byAgent["sprinkle-runner"]; r.Status != ci.StatusSuccess || r.URL != "http://ci/runs/1" {
		t.Errorf("sprinkle-runner report = %+v", r)
	}
	if r := byAgent["deploy"]; r.Status != ci.StatusFailure {
		t.Errorf("error state should map to failure: %+v", r)
	}
	if byAgent["sprinkle-runner"].Timestamp == "" {
		t.Error("missing timestamp")
	}
}
