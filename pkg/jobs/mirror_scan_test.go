package jobs

import (
	"context"
	"os"
	"os/exec"
	"testing"
)

func TestRefStateChangesOnlyWhenARefDoes(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.test",
			"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.test")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	state := func() string {
		t.Helper()
		s, err := refState(context.Background(), dir)
		if err != nil || s == "" {
			t.Fatalf("refState: %q, %v", s, err)
		}
		return s
	}
	run("init", "-q", "-b", "main")
	run("commit", "-q", "--allow-empty", "-m", "one")
	first := state()
	if state() != first {
		t.Fatal("state changed with no ref change")
	}
	// Housekeeping moves objects around but no ref.
	run("gc", "-q")
	if state() != first {
		t.Fatal("state changed after gc")
	}

	seen := map[string]string{first: "the start"}
	step := func(what string, args ...string) {
		t.Helper()
		run(args...)
		s := state()
		if prev, dup := seen[s]; dup {
			t.Fatalf("after %s the state is the same as after %s", what, prev)
		}
		seen[s] = what
	}
	step("a new commit", "commit", "-q", "--allow-empty", "-m", "two")
	step("a new branch", "branch", "feature")
	step("a new tag", "tag", "v1")
	step("a moved branch", "branch", "-f", "feature", "HEAD~1")
	step("a deleted branch", "branch", "-D", "feature")
}

func TestScannedRemembersTheLastState(t *testing.T) {
	s := &scanned{state: map[string]string{}}
	if s.done("team/app", "aaa") {
		t.Fatal("nothing recorded yet")
	}
	// An unreadable state never counts as done, even if one was recorded.
	s.record("team/app", "")
	if s.done("team/app", "") {
		t.Fatal("an empty state counted as scanned")
	}
	s.record("team/app", "aaa")
	if !s.done("team/app", "aaa") {
		t.Fatal("the recorded state is not done")
	}
	if s.done("team/app", "bbb") || s.done("team/other", "aaa") {
		t.Fatal("another state or another repository counted as scanned")
	}
}
