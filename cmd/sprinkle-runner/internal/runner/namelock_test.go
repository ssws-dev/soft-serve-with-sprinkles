package runner

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func writeWorkflow(t *testing.T, dir, file, body string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, file), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestWorkflowNames(t *testing.T) {
	dir := t.TempDir()
	writeWorkflow(t, dir, "ci.yml", "name: ci\non: [push]\n")
	writeWorkflow(t, dir, "other.yaml", "name: ci\non: [push]\n") // same name: one lock
	writeWorkflow(t, dir, "unnamed.yml", "on: [push]\n")          // act uses the file name
	writeWorkflow(t, dir, "broken.yml", "name: [unclosed\n")      // unparseable: file name
	writeWorkflow(t, dir, "release.yml", "name: Build & Release\non: push\n")
	writeWorkflow(t, dir, "notes.txt", "name: not a workflow\n")

	got, err := workflowNames(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"Build & Release", "broken.yml", "ci", "unnamed.yml"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("workflowNames = %q, want %q", got, want)
	}
}

func TestLockWorkflowNamesExcludesASharedName(t *testing.T) {
	old := lockPoll
	lockPoll = 5 * time.Millisecond
	t.Cleanup(func() { lockPoll = old })
	dir := filepath.Join(t.TempDir(), "locks") // created on demand

	unlockFirst, err := lockWorkflowNames(context.Background(), dir, []string{"ci", "release"}, &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}

	// A run with no name in common is not held up.
	unlockOther, err := lockWorkflowNames(context.Background(), dir, []string{"docs"}, &bytes.Buffer{})
	if err != nil {
		t.Fatalf("disjoint names: %v", err)
	}
	unlockOther()

	// A run that shares "ci" waits, and says why.
	var log bytes.Buffer
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel()
	if _, err := lockWorkflowNames(ctx, dir, []string{"build", "ci"}, &log); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("shared name while held: err = %v, want deadline exceeded", err)
	}
	if !strings.Contains(log.String(), `workflow named "ci"`) {
		t.Fatalf("wait not explained in the log: %q", log.String())
	}

	// Giving up released "build", which it had taken before blocking on "ci".
	unlockBuild, err := lockWorkflowNames(context.Background(), dir, []string{"build"}, &bytes.Buffer{})
	if err != nil {
		t.Fatalf("build still held after the waiter gave up: %v", err)
	}
	unlockBuild()

	// Once the first run finishes, the waiter gets through without a message.
	unlockFirst()
	log.Reset()
	unlockSecond, err := lockWorkflowNames(context.Background(), dir, []string{"build", "ci"}, &log)
	if err != nil {
		t.Fatalf("after release: %v", err)
	}
	unlockSecond()
	if log.Len() != 0 {
		t.Fatalf("logged a wait that did not happen: %q", log.String())
	}
}

func TestLockWorkflowNamesWaiterProceedsOnRelease(t *testing.T) {
	old := lockPoll
	lockPoll = 5 * time.Millisecond
	t.Cleanup(func() { lockPoll = old })
	dir := t.TempDir()

	unlockFirst, err := lockWorkflowNames(context.Background(), dir, []string{"ci"}, &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	got := make(chan error, 1)
	go func() {
		unlock, err := lockWorkflowNames(context.Background(), dir, []string{"ci"}, &bytes.Buffer{})
		if err == nil {
			unlock()
		}
		got <- err
	}()
	select {
	case err := <-got:
		t.Fatalf("second run got the lock while the first held it (err=%v)", err)
	case <-time.After(40 * time.Millisecond):
	}
	unlockFirst()
	select {
	case err := <-got:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("waiter never got the lock after release")
	}
}
