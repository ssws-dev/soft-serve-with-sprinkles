package runner

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// seedOriginRepo builds a bare repo with one commit on refs/heads/main and
// returns its path plus the commit SHA, so checkoutWorkspace has something
// real to fetch from.
func seedOriginRepo(t *testing.T) (string, string) {
	t.Helper()
	root := t.TempDir()
	work := filepath.Join(root, "work")
	bare := filepath.Join(root, "origin.git")

	run := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com",
			"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return string(out)
	}

	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	run(root, "init", "-q", "--bare", bare)
	run(root, "init", "-q", "-b", "main", work)
	if err := os.WriteFile(filepath.Join(work, "file.txt"), []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run(work, "add", ".")
	run(work, "commit", "-qm", "initial")
	run(work, "remote", "add", "origin", bare)
	run(work, "push", "-q", "origin", "main")

	sha := run(work, "rev-parse", "HEAD")
	return bare, sha[:40]
}

// A repo fetched by bare SHA leaves refs/ empty, and act's workspace copy drops
// empty directories — so the container gets a .git with no refs/ and git
// rejects it. checkoutWorkspace must leave a real file under refs/.
func TestCheckoutWorkspaceLeavesARef(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	origin, sha := seedOriginRepo(t)

	for _, ref := range []string{"refs/heads/main", "refs/tags/v1.2.3"} {
		t.Run(ref, func(t *testing.T) {
			src := t.TempDir()
			job := Job{Repo: "owner/repo", Ref: ref, SHA: sha}
			if err := checkoutWorkspace(context.Background(), src, origin, "", job, io.Discard); err != nil {
				t.Fatalf("checkoutWorkspace: %v", err)
			}

			// The working tree must actually be at the requested commit.
			head, err := exec.Command("git", "-C", src, "rev-parse", "HEAD").Output()
			if err != nil {
				t.Fatalf("rev-parse HEAD: %v", err)
			}
			if got := string(head[:40]); got != sha {
				t.Errorf("HEAD = %s, want %s", got, sha)
			}

			// And refs/ must contain at least one real file, or the whole
			// directory vanishes when act copies the workspace.
			var refFiles []string
			err = filepath.Walk(filepath.Join(src, ".git", "refs"),
				func(path string, info os.FileInfo, err error) error {
					if err != nil {
						return err
					}
					if !info.IsDir() {
						refFiles = append(refFiles, path)
					}
					return nil
				})
			if err != nil {
				t.Fatalf("walk refs: %v", err)
			}
			if len(refFiles) == 0 {
				t.Error("refs/ holds no files; act's copy would drop it and git " +
					"would reject the workspace as not a repository")
			}
		})
	}
}
