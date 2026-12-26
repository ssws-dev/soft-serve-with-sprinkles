package git

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// With NoDetachArgs, automatic gc has finished by the time the git command
// returns: nothing is left running in the background to be orphaned.
func TestNoDetachArgsKeepAutoGCInForeground(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.test",
			"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.test")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	run("init", "-q")
	// Enough loose objects that git's estimate (it samples one of the 256
	// object directories) is sure to cross the threshold.
	for i := 0; i < 2000; i++ {
		name := filepath.Join(dir, fmt.Sprintf("f%04d", i))
		if err := os.WriteFile(name, []byte(fmt.Sprintf("content %d", i)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run("add", "-A")
	run("commit", "-q", "-m", "objects")
	if strings.HasPrefix(run("count-objects"), "0 objects") {
		t.Fatal("setup: no loose objects")
	}
	run("config", "gc.auto", "1")

	run(append(append([]string{}, NoDetachArgs...), "gc", "--auto", "--quiet")...)

	if got := run("count-objects"); !strings.HasPrefix(got, "0 objects") {
		t.Fatalf("auto gc had not finished when the command returned: %s", got)
	}
}
