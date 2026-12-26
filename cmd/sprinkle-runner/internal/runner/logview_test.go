package runner

import (
	"strings"
	"testing"

	"ssws.dev/soft/pkg/actlog"
)

// sampleActLog mirrors nektos/act's push output: an unprefixed fetch preamble,
// a [workflow/job]-prefixed body with steps and a colored failure line, and an
// unprefixed epilogue.
const sampleActLog = "sprinkle-runner: direct SHA fetch failed, fetching refs/heads/main\n" +
	"[CI/build] 🚀  Start image=ghcr.io/catthehacker/ubuntu:act-latest\n" +
	"[CI/build] ⭐ Run Set up job\n" +
	"[CI/build]   ✅  Success - Set up job\n" +
	"[CI/build] ⭐ Run Main go test ./...\n" +
	"[CI/build]   | ok  \texample/foo\t0.412s\n" +
	"[CI/build]   | \x1b[31m--- FAIL: TestBar\x1b[0m\n" +
	"[CI/build]   ❌  Failure - Main go test ./... [6.2s]\n" +
	"[CI/build] 🏁  Job failed\n" +
	"Error: Job 'build' failed\n"

func TestRenderLogBodyStructure(t *testing.T) {
	rl := actlog.Parse(strings.NewReader(sampleActLog))
	var b strings.Builder
	renderLogBody(&b, pageData{State: "failure"}, rl)
	out := b.String()

	// Failed job and failed step auto-expanded.
	if !strings.Contains(out, `<details class="job" open>`) {
		t.Error("failed job not expanded")
	}
	if !strings.Contains(out, `<details class="step" open>`) {
		t.Error("failed step not expanded")
	}
	// Colored output preserved as a span, and no raw output line lost.
	if !strings.Contains(out, `<span class="af1">--- FAIL: TestBar</span>`) {
		t.Errorf("colored FAIL line not rendered: %s", out)
	}
	if !strings.Contains(out, "example/foo") {
		t.Error("passing output line dropped")
	}
	// The step name became a chip+summary, not lost.
	if !strings.Contains(out, "Main go test ./...") {
		t.Error("step name missing")
	}
}

func TestDeriveFromRunID(t *testing.T) {
	repo, sha, started := deriveFromRunID("owner__repo/20260714-150405-a1b2c3d4-0001")
	if repo != "owner/repo" {
		t.Errorf("repo = %q, want owner/repo", repo)
	}
	if sha != "a1b2c3d4" {
		t.Errorf("sha = %q, want a1b2c3d4", sha)
	}
	if started.IsZero() {
		t.Error("started time not parsed")
	}
}
