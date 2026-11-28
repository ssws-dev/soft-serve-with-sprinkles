package runner

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"syscall"
	"time"

	"gopkg.in/yaml.v3"
)

// act names a job's container after the workflow and the job and nothing
// else (act-<workflow>-<job>-<sha256 of the same string>), so two repos that
// both have a workflow "ci" with a job "test" ask Docker for the same
// container. Run at once, one run's cleanup removes the other's container
// ("No such container", "volume is in use"). The pool's per-repo lock cannot
// see that, and neither can a second runner on the same Docker daemon.
//
// So a run holds one lock per workflow name for as long as act is running.
// The locks are flock(2) files: they exclude other workers in this process
// and other runner processes pointed at the same directory alike.

// lockPoll is how often a waiting run retries a held lock.
var lockPoll = time.Second

// workflowNames returns the names act will give the workflows in dir (a
// repo's .github/workflows), sorted and without duplicates. A workflow with
// no usable name: goes by its file name, as it does in act.
func workflowNames(dir string) ([]string, error) {
	files, err := filepath.Glob(filepath.Join(dir, "*.y*ml"))
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, file := range files {
		name := filepath.Base(file)
		if raw, err := os.ReadFile(file); err == nil {
			var wf struct {
				Name string `yaml:"name"`
			}
			if yaml.Unmarshal(raw, &wf) == nil && wf.Name != "" {
				name = wf.Name
			}
		}
		seen[name] = true
	}
	names := make([]string, 0, len(seen))
	for name := range seen {
		names = append(names, name)
	}
	sort.Strings(names)
	return names, nil
}

// lockWorkflowNames takes the lock for every name, waiting for any that
// another run holds, and returns the function that frees them. The names
// must be sorted: every run then locks in the same order and two runs cannot
// each hold what the other is waiting for. It says so on logw when it has to
// wait, since the wait is otherwise an unexplained pause at the top of a log.
func lockWorkflowNames(ctx context.Context, dir string, names []string, logw io.Writer) (func(), error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("lock dir: %w", err)
	}
	var held []*os.File
	unlock := func() {
		for i := len(held) - 1; i >= 0; i-- {
			held[i].Close() //nolint:errcheck // closing drops the flock
		}
	}
	for _, name := range names {
		// Hashed: a workflow name is free text and must not become a path.
		path := filepath.Join(dir, fmt.Sprintf("%x.lock", sha256.Sum256([]byte(name))))
		f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
		if err != nil {
			unlock()
			return nil, fmt.Errorf("lock file: %w", err)
		}
		held = append(held, f)
		waiting := false
		for {
			err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
			if err == nil {
				break
			}
			if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR) {
				unlock()
				return nil, fmt.Errorf("lock workflow %q: %w", name, err)
			}
			if !waiting {
				waiting = true
				fmt.Fprintf(logw, "sprinkle-runner: another run has a workflow named %q; waiting for it to finish\n", name)
			}
			select {
			case <-ctx.Done():
				unlock()
				return nil, ctx.Err()
			case <-time.After(lockPoll):
			}
		}
	}
	return unlock, nil
}
