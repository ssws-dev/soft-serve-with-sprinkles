package runner

import (
	"html/template"
	"strings"
	"testing"
)

func TestAnsiToHTML(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string // substring the output must contain
		deny string // substring the output must NOT contain ("" = skip)
	}{
		{"plain", "hello world", "hello world", ""},
		{"fg red", "\x1b[31mred\x1b[0m", `<span class="af1">red</span>`, ""},
		{"bold green", "\x1b[1;32mok\x1b[0m", `<span class="ab af2">ok</span>`, ""},
		{"bright fg", "\x1b[91mx\x1b[0m", `<span class="af9">x</span>`, ""},
		{"reset closes span", "\x1b[31ma\x1b[0mb", `<span class="af1">a</span>b`, ""},
		{"cr collapse", "old text\rnew", "new", "old text"},
		{"strip cursor move", "\x1b[2Kclean", "clean", "\x1b["},
		{"html escaped", "<script>alert(1)</script>", "&lt;script&gt;", "<script>"},
		{"escaped inside span", "\x1b[31m<b>\x1b[0m", "&lt;b&gt;", "<b>"},
		{"truecolor consumed", "\x1b[38;2;255;0;0mhi\x1b[0m", "hi", "255"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := string(ansiToHTML(c.in))
			if !strings.Contains(got, c.want) {
				t.Errorf("ansiToHTML(%q) = %q, want substring %q", c.in, got, c.want)
			}
			if c.deny != "" && strings.Contains(got, c.deny) {
				t.Errorf("ansiToHTML(%q) = %q, must not contain %q", c.in, got, c.deny)
			}
		})
	}
}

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

func TestParseActLog(t *testing.T) {
	rl := parseActLog(strings.NewReader(sampleActLog))

	if len(rl.Jobs) != 1 {
		t.Fatalf("jobs = %d, want 1", len(rl.Jobs))
	}
	j := rl.Jobs[0]
	if j.Workflow != "CI" || j.ID != "build" {
		t.Errorf("job = %q/%q, want CI/build", j.Workflow, j.ID)
	}
	if j.Status != "failure" {
		t.Errorf("job status = %q, want failure", j.Status)
	}
	if len(j.Steps) != 2 {
		t.Fatalf("steps = %d, want 2", len(j.Steps))
	}
	if j.Steps[0].Name != "Set up job" || j.Steps[0].Status != "success" {
		t.Errorf("step0 = %+v", j.Steps[0])
	}
	if j.Steps[1].Name != "Main go test ./..." || j.Steps[1].Status != "failure" {
		t.Errorf("step1 name/status = %q/%q", j.Steps[1].Name, j.Steps[1].Status)
	}
	if j.Steps[1].Duration != "6.2s" {
		t.Errorf("step1 duration = %q, want 6.2s", j.Steps[1].Duration)
	}

	// The 🚀 Start line has no step open yet, so it belongs to job info.
	if !linesContain(j.Info, "Start image=") {
		t.Errorf("job info missing start line: %v", j.Info)
	}
	// Output lines must survive verbatim in the failing step's body.
	if !linesContain(j.Steps[1].Body, "ok  ") || !linesContain(j.Steps[1].Body, "--- FAIL: TestBar") {
		t.Errorf("step1 body dropped output: %v", j.Steps[1].Body)
	}
	if !linesContain(rl.Preamble, "direct SHA fetch failed") {
		t.Errorf("preamble missing fetch notice: %v", rl.Preamble)
	}
	if !linesContain(rl.Epilogue, "Error: Job") {
		t.Errorf("epilogue missing error line: %v", rl.Epilogue)
	}
}

func TestRenderLogBodyStructure(t *testing.T) {
	rl := parseActLog(strings.NewReader(sampleActLog))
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

func linesContain(lines []template.HTML, sub string) bool {
	for _, l := range lines {
		if strings.Contains(string(l), sub) {
			return true
		}
	}
	return false
}
