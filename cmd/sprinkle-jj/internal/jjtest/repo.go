// Package jjtest holds what the companion's tests stand on: a Git repository
// to build history in, a fake forge that checks tokens and serves Git over
// HTTP, and a fake jj-server that answers from a Git repository.
package jjtest

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Repo is a Git repository with a work tree.
type Repo struct {
	t   testing.TB
	Dir string
}

// NewRepo makes an empty repository on branch main.
func NewRepo(t testing.TB) *Repo {
	t.Helper()
	r := &Repo{t: t, Dir: t.TempDir()}
	r.Run(nil, "init", "-q", "-b", "main")
	return r
}

// GitDir is the repository's .git directory.
func (r *Repo) GitDir() string { return filepath.Join(r.Dir, ".git") }

// gitEnv is an environment in which git gives the same commit for the same
// content every time and reads nobody's configuration.
func gitEnv() []string {
	return append(os.Environ(), "GIT_AUTHOR_NAME=Ada Lovelace", "GIT_AUTHOR_EMAIL=ada@example.org",
		"GIT_COMMITTER_NAME=Ada Lovelace", "GIT_COMMITTER_EMAIL=ada@example.org",
		"GIT_AUTHOR_DATE=1700000000 +0000", "GIT_COMMITTER_DATE=1700000000 +0000",
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null", "GIT_TERMINAL_PROMPT=0")
}

// Run runs git in the work tree and returns what it printed. It fails the
// test if git fails.
func (r *Repo) Run(stdin []byte, args ...string) string {
	r.t.Helper()
	out, err := r.Try(stdin, args...)
	if err != nil {
		r.t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return out
}

// Try is Run for a command that may fail.
func (r *Repo) Try(stdin []byte, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = r.Dir
	cmd.Stdin = bytes.NewReader(stdin)
	cmd.Env = gitEnv()
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// Write writes a file in the work tree.
func (r *Repo) Write(name, content string) {
	r.t.Helper()
	p := filepath.Join(r.Dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

// Commit commits the work tree the way git does and returns the commit.
func (r *Repo) Commit(msg string) string {
	r.t.Helper()
	r.Run(nil, "add", "-A")
	r.Run(nil, "commit", "-q", "--allow-empty", "--allow-empty-message", "-m", msg)
	return r.Run(nil, "rev-parse", "HEAD")
}

// JJCommit commits the work tree the way jj does: a Git commit whose header
// carries the change ID after the committer. It moves HEAD to the new commit,
// so the next commit stacks on it, and returns the commit. changeID is 32
// letters k to z.
func (r *Repo) JJCommit(msg, changeID string) string {
	r.t.Helper()
	r.Run(nil, "add", "-A")
	tree := r.Run(nil, "write-tree")
	var raw strings.Builder
	raw.WriteString("tree " + tree + "\n")
	if parent, err := r.Try(nil, "rev-parse", "-q", "--verify", "HEAD"); err == nil {
		raw.WriteString("parent " + parent + "\n")
	}
	raw.WriteString("author Ada Lovelace <ada@example.org> 1700000100 +0100\n")
	raw.WriteString("committer Ada Lovelace <ada@example.org> 1700000200 -0330\n")
	raw.WriteString("change-id " + changeID + "\n\n" + msg)
	id := r.Run([]byte(raw.String()), "hash-object", "-t", "commit", "-w", "--stdin")
	r.Run(nil, "reset", "-q", "--soft", id)
	return id
}

// Checkout moves the work tree and HEAD to a commit, off any branch.
func (r *Repo) Checkout(id string) {
	r.t.Helper()
	r.Run(nil, "checkout", "-q", "--detach", id)
}
