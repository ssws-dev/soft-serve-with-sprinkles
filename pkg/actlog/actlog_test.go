package actlog

import (
	"encoding/json"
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
			got := string(ParseLine(c.in).HTML())
			if !strings.Contains(got, c.want) {
				t.Errorf("ParseLine(%q).HTML() = %q, want substring %q", c.in, got, c.want)
			}
			if c.deny != "" && strings.Contains(got, c.deny) {
				t.Errorf("ParseLine(%q).HTML() = %q, must not contain %q", c.in, got, c.deny)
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
	rl := Parse(strings.NewReader(sampleActLog))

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

func linesContain(lines []Line, sub string) bool {
	for _, l := range lines {
		if strings.Contains(string(l.HTML()), sub) {
			return true
		}
	}
	return false
}

// The JSON the web UI reads: text with palette indices, and nothing that
// could reach a terminal or a page as markup.
func TestLinesAsJSON(t *testing.T) {
	line := ParseLine("plain \x1b[1;31mbold red\x1b[0m <b>&\x1b]0;title\x07\x1b[2J\x07 \x1b[42mon green\x1b[0m")
	got, err := json.Marshal(line)
	if err != nil {
		t.Fatal(err)
	}
	want := `[{"t":"plain "},{"t":"bold red","fg":1,"b":true},{"t":" \u003cb\u003e\u0026 "},{"t":"on green","bg":2}]`
	if string(got) != want {
		t.Fatalf("json = %s\nwant   %s", got, want)
	}
	if line.Text() != "plain bold red <b>& on green" {
		t.Fatalf("text = %q", line.Text())
	}
	// Palette index 0 (black) is a colour, not "no colour".
	if got, _ := json.Marshal(ParseLine("\x1b[30mx")); string(got) != `[{"t":"x","fg":0}]` {
		t.Fatalf("black foreground lost: %s", got)
	}
}

// act pads job names to a common width; the padding is not part of the name.
func TestJobNamesAreTrimmed(t *testing.T) {
	run := Parse(strings.NewReader("[CI/tidy       ] ⭐ Run one\n[CI/tidy       ]   | x\n[CI/cross-build] ⭐ Run one\n"))
	if len(run.Jobs) != 2 || run.Jobs[0].ID != "tidy" || run.Jobs[1].ID != "cross-build" {
		t.Fatalf("jobs = %+v", run.Jobs)
	}
	if len(run.Jobs[0].Steps) != 1 || run.Jobs[0].Steps[0].Body[0].Text() != "x" {
		t.Fatalf("padded prefix not stripped from output: %+v", run.Jobs[0].Steps)
	}
}

func TestDisplayStatus(t *testing.T) {
	open := Parse(strings.NewReader("[CI/a] ⭐ Run one\n[CI/a]   ✅  Success - one\n[CI/a] ⭐ Run two\n[CI/a]   | working\n"))
	if got := open.Jobs[0].DisplayStatus(); got != "" {
		t.Errorf("job with an open step = %q, want unknown", got)
	}
	failed := Parse(strings.NewReader("[CI/a] ⭐ Run one\n[CI/a]   ❌  Failure - one\n"))
	if got := failed.Jobs[0].DisplayStatus(); got != "failure" {
		t.Errorf("job with a failed step = %q", got)
	}
}

// A log from something other than act keeps every line, in order, and is
// not cut into "jobs" just because its lines start with a bracket.
func TestParsePlainLog(t *testing.T) {
	const log = "[2026-12-25T22:58:10] received team/app refs/heads/main\n" +
		"[2026-12-25T22:58:41] step build: \x1b[32mok\x1b[0m\n" +
		"cargo: Compiling app v0.1.0\n" +
		"\n" +
		"[2026-12-25T23:01:02] deployed\n"
	run := Parse(strings.NewReader(log))
	if len(run.Jobs) != 0 || len(run.Epilogue) != 0 {
		t.Fatalf("jobs = %d, epilogue = %d, want a plain log", len(run.Jobs), len(run.Epilogue))
	}
	var got []string
	for _, l := range run.Preamble {
		got = append(got, l.Text())
	}
	want := []string{
		"[2026-12-25T22:58:10] received team/app refs/heads/main",
		"[2026-12-25T22:58:41] step build: ok",
		"cargo: Compiling app v0.1.0",
		"",
		"[2026-12-25T23:01:02] deployed",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("lines = %q", got)
	}
	// Colour survives.
	if l := run.Preamble[1]; len(l) != 2 || l[1].FG == nil {
		t.Fatalf("second line spans = %+v", l)
	}

	// An act run that has only just started is still act's.
	started := Parse(strings.NewReader("fetching\n[CI/build] 🚀  Start image=x\n[CI/build]   🐳  docker pull\n"))
	if len(started.Jobs) != 1 || started.Jobs[0].ID != "build" || len(started.Preamble) != 1 {
		t.Fatalf("a starting act run parsed as %+v", started)
	}
}
